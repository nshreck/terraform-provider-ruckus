package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

// TestProviderSchema catches invalid schemas without needing the Terraform CLI.
func TestProviderSchema(t *testing.T) {
	server, err := providerserver.NewProtocol6WithError(New())()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		t.Errorf("schema diagnostic: %s: %s", d.Summary, d.Detail)
	}
	for _, name := range []string{"ruckus_wlan", "ruckus_wlan_group"} {
		if resp.ResourceSchemas[name] == nil {
			t.Errorf("resource %s is not registered", name)
		}
	}
	for _, name := range []string{"ruckus_zone", "ruckus_wlans", "ruckus_wlan_groups"} {
		if resp.DataSourceSchemas[name] == nil {
			t.Errorf("data source %s is not registered", name)
		}
	}
}

func TestLoginForServiceTicket(t *testing.T) {
	tests := map[string]struct {
		status     int
		body       string
		domain     string
		wantBody   string
		wantTicket string
		wantErr    string
	}{
		"success": {
			status: 200, body: `{"serviceTicket":"ST-1"}`, domain: "System",
			wantBody: `{"username":"u","password":"p","domain":"System"}`, wantTicket: "ST-1",
		},
		"domain omitted when empty": {
			status: 200, body: `{"serviceTicket":"ST-1"}`,
			wantBody: `{"username":"u","password":"p"}`, wantTicket: "ST-1",
		},
		"bad credentials": {status: 401, body: `{}`, wantErr: "http status 401"},
		"missing ticket":  {status: 200, body: `{}`, wantErr: "missing serviceTicket"},
		"invalid JSON":    {status: 200, body: `<html>`, wantErr: "invalid character"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			var gotPath, gotBody string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var raw json.RawMessage
				_ = json.NewDecoder(r.Body).Decode(&raw)
				gotPath, gotBody = r.Method+" "+r.URL.Path, string(raw)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			ticket, err := LoginForServiceTicket(context.Background(), srv.Client(), srv.URL, "v13_1", "u", "p", tc.domain)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if ticket != tc.wantTicket {
				t.Errorf("ticket = %q, want %q", ticket, tc.wantTicket)
			}
			if want := "POST /wsg/api/public/v13_1/serviceTicket"; gotPath != want {
				t.Errorf("request = %q, want %q", gotPath, want)
			}
			if gotBody != tc.wantBody {
				t.Errorf("body = %s, want %s", gotBody, tc.wantBody)
			}
		})
	}
}

func TestDoGETStatusHandling(t *testing.T) {
	for status, wantErr := range map[int]bool{200: false, 201: false, 299: false, 400: true, 404: true, 500: true} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"id":"x"}`))
		}))
		var out wlanID
		err := doGET(context.Background(), srv.Client(), srv.URL, &out)
		if (err != nil) != wantErr {
			t.Errorf("status %d: error = %v, want error: %t", status, err, wantErr)
		}
		if !wantErr && out.ID != "x" {
			t.Errorf("status %d: body was not decoded: %+v", status, out)
		}
		// A nil destination must not attempt to decode the body.
		if err := doGET(context.Background(), srv.Client(), srv.URL, nil); (err != nil) != wantErr {
			t.Errorf("status %d, nil out: error = %v, want error: %t", status, err, wantErr)
		}
		srv.Close()
	}
}

func TestBuildCreateWLANReq(t *testing.T) {
	tests := map[string]struct {
		plan WLANModel
		want string
	}{
		"minimal": {
			plan: WLANModel{Name: types.StringValue("n"), SSID: types.StringValue("s"), Description: types.StringNull()},
			want: `{"name":"n","ssid":"s","accessTunnelType":"RuckusGRE"}`,
		},
		"unknown description omitted": {
			plan: WLANModel{Name: types.StringValue("n"), SSID: types.StringValue("s"), Description: types.StringUnknown()},
			want: `{"name":"n","ssid":"s","accessTunnelType":"RuckusGRE"}`,
		},
		"full": {
			plan: WLANModel{
				Name: types.StringValue("n"), SSID: types.StringValue("s"), Description: types.StringValue("d"),
				Encryption: &WLANEncryptionModel{
					Mode: types.StringValue("WPA2"), Passphrase: types.StringValue("secret12"), Algorithm: types.StringValue("AES"),
				},
				VLAN:                &WLANVLANModel{AccessVLAN: types.Int64Value(20)},
				AccessTunnelProfile: &WLANAccessTunnelProfileModel{Name: types.StringValue("dp")},
				// An explicit false must be sent, not dropped by omitempty.
				AdvancedOptions: &WLANAdvancedOptionsModel{ClientIsolationEnabled: types.BoolValue(false)},
			},
			want: `{"name":"n","ssid":"s","description":"d",` +
				`"encryption":{"method":"WPA2","passphrase":"secret12","algorithm":"AES"},` +
				`"vlan":{"accessVlan":20},"accessTunnelType":"RuckusGRE","accessTunnelProfile":{"name":"dp"},` +
				`"advancedOptions":{"clientIsolationEnabled":false}}`,
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := json.Marshal(buildCreateWLANReq(&tc.plan))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Errorf("payload mismatch\n got: %s\nwant: %s", got, tc.want)
			}
		})
	}
}
