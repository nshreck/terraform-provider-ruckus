package provider

import (
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// These tests drive the provider through a real Terraform CLI against
// fakeController. They run only when TF_ACC is set and need no credentials.

var protoV6Factories = map[string]func() (tfprotov6.ProviderServer, error){
	"ruckus": providerserver.NewProtocol6WithError(New()),
}

// skipKnownBug skips a test that describes correct behavior the provider does not
// have yet. Set RUN_KNOWN_BUGS=1 to run it; remove the call once the bug is fixed.
func skipKnownBug(t *testing.T, reason string) {
	t.Helper()
	if os.Getenv("RUN_KNOWN_BUGS") == "" {
		t.Skip("known bug: " + reason)
	}
}

func (f *fakeController) config(body string) string {
	return f.configWithPassword(fakePassword, body)
}

func (f *fakeController) configWithPassword(password, body string) string {
	return fmt.Sprintf(`
provider "ruckus" {
  host     = %q
  username = %q
  password = %q
}
`, f.URL, fakeUser, password) + body
}

func (f *fakeController) checkDestroy(*terraform.State) error { return f.empty() }

func (f *fakeController) checkMembers(group string, want ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		got, ok := f.members(group)
		if !ok {
			return fmt.Errorf("group %q does not exist on the controller", group)
		}
		if !slices.Equal(got, want) {
			return fmt.Errorf("group %q members = %v, want %v", group, got, want)
		}
		return nil
	}
}

func TestAccProvider_badCredentials(t *testing.T) {
	f := newFakeController(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories,
		Steps: []resource.TestStep{{
			Config:      f.configWithPassword("wrong", `data "ruckus_zone" "t" { name = "HQ" }`),
			ExpectError: regexp.MustCompile(`login failed[\s\S]*http status 401`),
		}},
	})
}

func TestAccZoneDataSource(t *testing.T) {
	f := newFakeController(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories,
		Steps: []resource.TestStep{
			{
				Config: f.config(`data "ruckus_zone" "t" { name = "HQ" }`),
				Check:  resource.TestCheckResourceAttr("data.ruckus_zone.t", "id", fakeZoneID),
			},
			{
				Config:      f.config(`data "ruckus_zone" "t" { name = "nope" }`),
				ExpectError: regexp.MustCompile(`zone not found by name`),
			},
		},
	})
}

func TestAccListDataSources(t *testing.T) {
	f := newFakeController(t)
	f.addWLAN("wlan-a", map[string]any{
		"name": "corp", "ssid": "Corp", "description": "staff",
		"encryption":          map[string]any{"method": "WPA2", "passphrase": "secret12", "algorithm": "AES"},
		"vlan":                map[string]any{"accessVlan": 20},
		"accessTunnelProfile": map[string]any{"name": "dp"},
	})
	const wlans, groups = "data.ruckus_wlans.t", "data.ruckus_wlan_groups.t"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories,
		Steps: []resource.TestStep{{
			Config: f.config(`
data "ruckus_wlans" "t" { zone_id = "zone-1" }
data "ruckus_wlan_groups" "t" { zone_id = "zone-1" }
`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(wlans, "wlans.#", "1"),
				resource.TestCheckResourceAttr(wlans, "wlans.0.id", "wlan-a"),
				resource.TestCheckResourceAttr(wlans, "wlans.0.description", "staff"),
				resource.TestCheckResourceAttr(wlans, "wlans.0.encryption.mode", "WPA2"),
				resource.TestCheckResourceAttr(wlans, "wlans.0.vlan.access_vlan", "20"),
				resource.TestCheckResourceAttr(wlans, "wlans.0.access_tunnel_profile.name", "dp"),
				resource.TestCheckNoResourceAttr(wlans, "wlans.0.group_id"),
				resource.TestCheckResourceAttr(groups, "groups.#", "1"),
				resource.TestCheckResourceAttr(groups, "groups.0.name", "default"),
				resource.TestCheckResourceAttr(groups, "groups.0.members.0", "wlan-a"),
			),
		}},
	})
}

const wlanFull = `
resource "ruckus_wlan" "t" {
  zone_id     = "zone-1"
  name        = "corp"
  ssid        = "Corp"
  description = "staff"
  encryption {
    mode       = "WPA2"
    passphrase = "secret12"
    algorithm  = "AES"
  }
  vlan {
    access_vlan = 20
  }
  access_tunnel_profile {
    name = "dp"
  }
  advanced_options {
    client_isolation_enabled = false
  }
}
`

// Each step also asserts an empty plan afterwards, which catches attributes
// that do not round-trip through Create and Read.
func TestAccWLAN_createAndRecreate(t *testing.T) {
	f := newFakeController(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories,
		CheckDestroy:             f.checkDestroy,
		Steps: []resource.TestStep{
			{
				Config: f.config(wlanFull),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ruckus_wlan.t", "id", "wlan-1"),
					resource.TestCheckResourceAttr("ruckus_wlan.t", "encryption.mode", "WPA2"),
					resource.TestCheckResourceAttr("ruckus_wlan.t", "vlan.access_vlan", "20"),
					resource.TestCheckResourceAttr("ruckus_wlan.t", "advanced_options.client_isolation_enabled", "false"),
				),
			},
			{
				// Deleted out of band: Read must drop it so it is created again.
				PreConfig: f.removeAll,
				Config:    f.config(wlanFull),
				Check:     resource.TestCheckResourceAttr("ruckus_wlan.t", "id", "wlan-2"),
			},
		},
	})
}

func TestAccWLAN_update(t *testing.T) {
	skipKnownBug(t, "id is unknown during Update, so requests are sent without an ID; it needs UseStateForUnknown")
	f := newFakeController(t)
	cfg := func(ssid string, vlan int) string {
		return f.config(fmt.Sprintf(`
resource "ruckus_wlan" "t" {
  zone_id = "zone-1"
  name    = "corp"
  ssid    = %q
  vlan {
    access_vlan = %d
  }
  access_tunnel_profile {
    name = "dp"
  }
}
`, ssid, vlan))
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories,
		CheckDestroy:             f.checkDestroy,
		Steps: []resource.TestStep{
			{Config: cfg("Corp", 20)},
			{
				Config: cfg("Corp-2", 30),
				Check: resource.ComposeAggregateTestCheckFunc(
					// Same ID: updated in place rather than replaced.
					resource.TestCheckResourceAttr("ruckus_wlan.t", "id", "wlan-1"),
					resource.TestCheckResourceAttr("ruckus_wlan.t", "ssid", "Corp-2"),
					func(*terraform.State) error {
						if got := f.body("PUT /rkszones/zone-1/wlans/wlan-1")["ssid"]; got != "Corp-2" {
							return fmt.Errorf("controller received ssid %v, want Corp-2", got)
						}
						return nil
					},
				),
			},
		},
	})
}

func TestAccWLAN_withoutTunnelProfile(t *testing.T) {
	skipKnownBug(t, "access_tunnel_profile.name is Required, which makes the optional block mandatory")
	f := newFakeController(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories,
		CheckDestroy:             f.checkDestroy,
		Steps: []resource.TestStep{{
			Config: f.config(`
resource "ruckus_wlan" "t" {
  zone_id = "zone-1"
  name    = "corp"
  ssid    = "Corp"
}
`),
		}},
	})
}

func TestAccWLAN_errors(t *testing.T) {
	f := newFakeController(t)
	f.fail("POST /rkszones/zone-1/wlans", http.StatusUnprocessableEntity)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories,
		CheckDestroy:             f.checkDestroy,
		Steps: []resource.TestStep{
			{
				Config: f.config(`
resource "ruckus_wlan" "t" {
  zone_id = "zone-1"
  name    = "corp"
  ssid    = "Corp"
  encryption {
    mode = "ROT13"
  }
}
`),
				ExpectError: regexp.MustCompile(`Invalid Attribute Value Match`),
			},
			{
				// The controller's message is surfaced with the ticket masked.
				Config:      f.config(wlanFull),
				ExpectError: regexp.MustCompile(`status 422:[\s\S]*injected\s+failure[\s\S]*serviceTicket=REDACTED`),
			},
			{
				// The failed create left nothing behind, so a retry succeeds.
				PreConfig: f.clearFailures,
				Config:    f.config(wlanFull),
			},
		},
	})
}

const twoWLANs = `
resource "ruckus_wlan" "a" {
  zone_id = "zone-1"
  name    = "a"
  ssid    = "a"
  access_tunnel_profile {
    name = "dp"
  }
}
resource "ruckus_wlan" "b" {
  zone_id    = "zone-1"
  name       = "b"
  ssid       = "b"
  access_tunnel_profile {
    name = "dp"
  }
  depends_on = [ruckus_wlan.a] # keeps the generated IDs predictable
}
`

func TestAccWLANGroup_create(t *testing.T) {
	f := newFakeController(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories,
		CheckDestroy:             f.checkDestroy,
		Steps: []resource.TestStep{{
			Config: f.config(twoWLANs + `
resource "ruckus_wlan_group" "t" {
  zone_id     = "zone-1"
  name        = "floor1"
  description = "first floor"
  wlan_ids    = [ruckus_wlan.a.id]
}
`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("ruckus_wlan_group.t", "description", "first floor"),
				resource.TestCheckResourceAttr("ruckus_wlan_group.t", "members.#", "1"),
				// The WLAN moves out of the default group; the other one stays.
				f.checkMembers("floor1", "wlan-1"),
				f.checkMembers("default", "wlan-2"),
			),
		}},
	})
}

func TestAccWLANGroup_update(t *testing.T) {
	skipKnownBug(t, "id is unknown during Update, so requests are sent without an ID; it needs UseStateForUnknown")
	f := newFakeController(t)
	cfg := func(name, wlan string) string {
		return f.config(twoWLANs + fmt.Sprintf(`
resource "ruckus_wlan_group" "t" {
  zone_id  = "zone-1"
  name     = %q
  wlan_ids = [ruckus_wlan.%s.id]
}
`, name, wlan))
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories,
		CheckDestroy:             f.checkDestroy,
		Steps: []resource.TestStep{
			{Config: cfg("floor1", "a")},
			{
				Config: cfg("floor2", "b"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("ruckus_wlan_group.t", "members.0", "wlan-2"),
					f.checkMembers("floor2", "wlan-2"),
				),
			},
		},
	})
}
