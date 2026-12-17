package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework-validators/objectvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type WLANResource struct{ client *APIClient }

type WLANEncryptionModel struct {
	Mode       types.String `tfsdk:"mode"`
	Passphrase types.String `tfsdk:"passphrase"`
	Algorithm  types.String `tfsdk:"algorithm"`
}
type WLANVLANModel struct {
	AccessVLAN types.Int64 `tfsdk:"access_vlan"`
}
type WLANAccessTunnelProfileModel struct {
	Name types.String `tfsdk:"name"`
}

type WLANAdvancedOptionsModel struct {
	ClientIsolationEnabled types.Bool `tfsdk:"client_isolation_enabled"`
}

type WLANModel struct {
	ID          types.String `tfsdk:"id"`
	ZoneID      types.String `tfsdk:"zone_id"`
	Name        types.String `tfsdk:"name"`
	SSID        types.String `tfsdk:"ssid"`
	Description types.String `tfsdk:"description"`
	GroupID     types.String `tfsdk:"group_id"`

	Encryption          *WLANEncryptionModel          `tfsdk:"encryption"`
	VLAN                *WLANVLANModel                `tfsdk:"vlan"`
	AccessTunnelProfile *WLANAccessTunnelProfileModel `tfsdk:"access_tunnel_profile"`
	AdvancedOptions     *WLANAdvancedOptionsModel     `tfsdk:"advanced_options"`
}

func buildCreateWLANReq(plan *WLANModel) createWLANReq {
	req := createWLANReq{
		Name:             plan.Name.ValueString(),
		SSID:             plan.SSID.ValueString(),
		AccessTunnelType: "RuckusGRE",
	}
	if !plan.Description.IsNull() && !plan.Description.IsUnknown() {
		req.Description = plan.Description.ValueString()
	}

	if plan.Encryption != nil {
		s := &wlanEncryption{}
		if !plan.Encryption.Mode.IsNull() {
			s.Mode = plan.Encryption.Mode.ValueString()
		}
		if !plan.Encryption.Passphrase.IsNull() {
			s.Passphrase = plan.Encryption.Passphrase.ValueString()
		}
		if !plan.Encryption.Algorithm.IsNull() {
			s.Algorithm = plan.Encryption.Algorithm.ValueString()
		}
		req.Encryption = s
	}

	if plan.VLAN != nil {
		v := &wlanVLAN{}
		if !plan.VLAN.AccessVLAN.IsNull() {
			av := int(plan.VLAN.AccessVLAN.ValueInt64())
			v.AccessVLAN = &av
		}
		req.VLAN = v
	}

	if plan.AccessTunnelProfile != nil {
		atp := &wlanAccessTunnelProfile{}
		if !plan.AccessTunnelProfile.Name.IsNull() {
			atp.Name = plan.AccessTunnelProfile.Name.ValueString()
		}
		req.AccessTunnelProfile = atp
	}

	if plan.AdvancedOptions != nil {
		ao := &wlanAdvancedOptions{}
		if !plan.AdvancedOptions.ClientIsolationEnabled.IsNull() {
			cie := plan.AdvancedOptions.ClientIsolationEnabled.ValueBool()
			ao.ClientIsolationEnabled = &cie
		}
		req.AdvancedOptions = ao
	}

	return req
}

func NewWLANResource() resource.Resource { return &WLANResource{} }

func (r *WLANResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "ruckus_wlan"
}

func (r *WLANResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a WLAN in a SmartZone zone.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "Unique identifier of the WLAN.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"zone_id": schema.StringAttribute{
				Required:    true,
				Description: "ID of the zone the WLAN belongs to.",
			},
			"name": schema.StringAttribute{
				Required:    true,
				Description: "Name of the WLAN.",
			},
			"ssid": schema.StringAttribute{
				Required:    true,
				Description: "SSID broadcast by the WLAN.",
			},
			"description": schema.StringAttribute{
				Optional:    true,
				Description: "Description of the WLAN.",
			},
			"group_id": schema.StringAttribute{
				Optional: true,
				Computed: true,
				Description: "ID of the WLAN group the WLAN belongs to. Setting it moves the WLAN into that group, " +
					"taking it out of the group it was in (the zone's `default` group for a new WLAN). " +
					"When omitted, the WLAN's current group is reported. Do not manage the same WLAN with " +
					"both this attribute and the `wlan_ids` of a `ruckus_wlan_group`.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
		Blocks: map[string]schema.Block{
			"encryption": schema.SingleNestedBlock{
				Description: "Encryption settings for the WLAN.",
				Attributes: map[string]schema.Attribute{
					"mode": schema.StringAttribute{
						Optional:    true,
						Description: "Encryption method. One of `WPA2`, `WPA_Mixed`, `WEP_64`, `WEP_128`, `None`, `WPA3`, `WPA23_Mixed`, `OWE`, `OWE_Transition`.",
						Validators: []validator.String{
							stringvalidator.OneOf("WPA2", "WPA_Mixed", "WEP_64", "WEP_128", "None", "WPA3", "WPA23_Mixed", "OWE", "OWE_Transition"),
						},
					},
					"passphrase": schema.StringAttribute{
						Optional:    true,
						Sensitive:   true,
						Description: "Pre-shared key for PSK-based modes.",
					},
					"algorithm": schema.StringAttribute{
						Optional:    true,
						Description: "Encryption algorithm (e.g. `AES`, `TKIP_AES`, `AES_GCMP_256`). Valid values depend on `mode` and controller firmware.",
					},
				},
			},
			"vlan": schema.SingleNestedBlock{
				Description: "VLAN settings for the WLAN.",
				Attributes: map[string]schema.Attribute{
					"access_vlan": schema.Int64Attribute{
						Optional:    true,
						Description: "Static access VLAN ID for client traffic.",
					},
				},
			},
			"access_tunnel_profile": schema.SingleNestedBlock{
				Description: "Access tunnel profile used to tunnel WLAN traffic to the data plane.",
				// The block is optional, so "name" cannot be Required: a required attribute
				// in a SingleNestedBlock makes the whole block mandatory.
				Validators: []validator.Object{
					objectvalidator.AlsoRequires(path.MatchRelative().AtName("name")),
				},
				Attributes: map[string]schema.Attribute{
					"name": schema.StringAttribute{
						Optional:    true,
						Description: "Name of the access tunnel profile. Required when the block is present.",
					},
				},
			},
			"advanced_options": schema.SingleNestedBlock{
				Description: "Advanced WLAN options.",
				Attributes: map[string]schema.Attribute{
					"client_isolation_enabled": schema.BoolAttribute{
						Optional:    true,
						Description: "Prevent wireless clients on the WLAN from communicating with each other.",
					},
				},
			},
		},
	}
}

func (r *WLANResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData != nil {
		r.client = req.ProviderData.(*APIClient)
	}
}

// ---- API payloads (example fields; verify against your controller OpenAPI) ----
// Encryption
type wlanEncryption struct {
	// e.g., "WPA2", "WPA_Mixed", "WEP_64", "WEP_128", "None", "WPA3", "WPA23_Mixed", "OWE", "OWE_Transition"
	Mode string `json:"method,omitempty"`
	// For PSK modes
	Passphrase string `json:"passphrase,omitempty"`
	// e.g., "ccmp", "tkip_ccmp", "sae", "owe" (depends on mode)
	Algorithm string `json:"algorithm,omitempty"`
}

// VLAN
type wlanVLAN struct {
	AccessVLAN *int `json:"accessVlan,omitempty"`
}

type wlanAccessTunnelProfile struct {
	Name string `json:"name,omitempty"`
}

type wlanAdvancedOptions struct {
	ClientIsolationEnabled *bool `json:"clientIsolationEnabled,omitempty"`
}

type createWLANReq struct {
	Name                string                   `json:"name"`
	SSID                string                   `json:"ssid"`
	Description         string                   `json:"description,omitempty"`
	Encryption          *wlanEncryption          `json:"encryption,omitempty"`
	VLAN                *wlanVLAN                `json:"vlan,omitempty"`
	AccessTunnelType    string                   `json:"accessTunnelType,omitempty"`
	AccessTunnelProfile *wlanAccessTunnelProfile `json:"accessTunnelProfile,omitempty"`
	AdvancedOptions     *wlanAdvancedOptions     `json:"advancedOptions,omitempty"`
}

type wlanID struct {
	ID string `json:"id"`
}

type createWLANResp wlanID

type wlanResponse struct {
	ID                  string                   `json:"id"`
	ZoneID              string                   `json:"zoneId,omitempty"`
	Name                string                   `json:"name"`
	SSID                string                   `json:"ssid"`
	Description         string                   `json:"description,omitempty"`
	GroupID             string                   `json:"groupId,omitempty"`
	Encryption          *wlanEncryption          `json:"encryption,omitempty"`
	VLAN                *wlanVLAN                `json:"vlan,omitempty"`
	AccessTunnelProfile *wlanAccessTunnelProfile `json:"accessTunnelProfile,omitempty"`
	AdvancedOptions     *wlanAdvancedOptions     `json:"advancedOptions,omitempty"`
}

func (r *WLANResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("provider not configured", "missing API client")
		return
	}
	var plan WLANModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	q := url.Values{}
	q.Set("serviceTicket", r.client.ServiceTicket)

	endpoint := fmt.Sprintf("%s/wsg/api/public/%s/rkszones/%s/wlans?%s",
		r.client.BaseURL, r.client.APIVersion, plan.ZoneID.ValueString(), q.Encode())

	payload := buildCreateWLANReq(&plan)
	body, _ := json.Marshal(payload)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		resp.Diagnostics.AddError("create failed", redacted(err))
		return
	}
	httpReq.Header.Set("Content-Type", "application/json;charset=UTF-8")

	httpResp, err := r.client.HTTP.Do(httpReq)
	if err != nil {
		resp.Diagnostics.AddError("create failed", redacted(err))
		return
	}
	defer func() {
		if cerr := httpResp.Body.Close(); cerr != nil {
			resp.Diagnostics.AddWarning("response close failed", redacted(cerr))
		}
	}()

	if httpResp.StatusCode < 200 || httpResp.StatusCode > 299 {
		bodyBytes, _ := io.ReadAll(httpResp.Body)
		resp.Diagnostics.AddError("create failed", fmt.Sprintf("status %d: %s", httpResp.StatusCode, redactString(string(bodyBytes))))
		return
	}
	var cr createWLANResp
	if err := json.NewDecoder(httpResp.Body).Decode(&cr); err != nil {
		resp.Diagnostics.AddError("decode failed", redacted(err))
		return
	}
	plan.ID = types.StringValue(cr.ID)

	groupID, err := r.client.placeWLANInGroup(ctx, plan.ZoneID.ValueString(), cr.ID, "", plan.GroupID)
	if err != nil {
		// The WLAN exists: save it so Terraform marks it tainted instead of losing it.
		plan.GroupID = types.StringNull()
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		resp.Diagnostics.AddError("move WLAN to group failed", redacted(err))
		return
	}
	plan.GroupID = groupID

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *WLANResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("provider not configured", "missing API client")
		return
	}
	var state WLANModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	q := url.Values{}
	q.Set("serviceTicket", r.client.ServiceTicket)
	endpoint := fmt.Sprintf("%s/wsg/api/public/%s/rkszones/%s/wlans/%s?%s",
		r.client.BaseURL, r.client.APIVersion, state.ZoneID.ValueString(), state.ID.ValueString(), q.Encode())

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		resp.Diagnostics.AddError("create read request failed", redacted(err))
		return
	}
	httpReq.Header.Set("Content-Type", "application/json;charset=UTF-8")

	httpResp, err := r.client.HTTP.Do(httpReq)
	if err != nil {
		resp.Diagnostics.AddError("read request failed to send", redacted(err))
		return
	}
	defer func() {
		if cerr := httpResp.Body.Close(); cerr != nil {
			resp.Diagnostics.AddWarning("response close failed", redacted(cerr))
		}
	}()

	if httpResp.StatusCode == http.StatusNotFound {
		resp.State.RemoveResource(ctx)
		return
	}
	if httpResp.StatusCode < 200 || httpResp.StatusCode > 299 {
		bodyBytes, _ := io.ReadAll(httpResp.Body)
		resp.Diagnostics.AddError("read request response out of range", fmt.Sprintf("status %d: %s at endpoint: %s", httpResp.StatusCode, redactString(string(bodyBytes)), redactString(endpoint)))
		return
	}

	var out wlanResponse
	if err := json.NewDecoder(httpResp.Body).Decode(&out); err != nil {
		resp.Diagnostics.AddError("decode failed", redacted(err))
		return
	}
	state.ID = types.StringValue(out.ID)
	if out.ZoneID != "" {
		state.ZoneID = types.StringValue(out.ZoneID)
	}
	state.Name = types.StringValue(out.Name)
	state.SSID = types.StringValue(out.SSID)
	if out.Description != "" {
		state.Description = types.StringValue(out.Description)
	} else {
		state.Description = types.StringNull()
	}
	groupID, err := r.client.currentGroupID(ctx, state.ZoneID.ValueString(), state.ID.ValueString(), out.GroupID, state.GroupID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("read WLAN group membership failed", redacted(err))
		return
	}
	state.GroupID = groupID

	if out.Encryption != nil {
		state.Encryption = &WLANEncryptionModel{}
		if out.Encryption.Mode != "" {
			state.Encryption.Mode = types.StringValue(out.Encryption.Mode)
		} else {
			state.Encryption.Mode = types.StringNull()
		}
		if out.Encryption.Passphrase != "" {
			state.Encryption.Passphrase = types.StringValue(out.Encryption.Passphrase)
		} else {
			state.Encryption.Passphrase = types.StringNull()
		}
		if out.Encryption.Algorithm != "" {
			state.Encryption.Algorithm = types.StringValue(out.Encryption.Algorithm)
		} else {
			state.Encryption.Algorithm = types.StringNull()
		}
	} else {
		state.Encryption = nil
	}

	if out.VLAN != nil {
		state.VLAN = &WLANVLANModel{}
		if out.VLAN.AccessVLAN != nil {
			state.VLAN.AccessVLAN = types.Int64Value(int64(*out.VLAN.AccessVLAN))
		} else {
			state.VLAN.AccessVLAN = types.Int64Null()
		}
	} else {
		state.VLAN = nil
	}

	if out.AccessTunnelProfile != nil {
		state.AccessTunnelProfile = &WLANAccessTunnelProfileModel{}
		if out.AccessTunnelProfile.Name != "" {
			state.AccessTunnelProfile.Name = types.StringValue(out.AccessTunnelProfile.Name)
		} else {
			state.AccessTunnelProfile.Name = types.StringNull()
		}
	} else {
		state.AccessTunnelProfile = nil
	}

	if out.AdvancedOptions != nil {
		state.AdvancedOptions = &WLANAdvancedOptionsModel{}
		if out.AdvancedOptions.ClientIsolationEnabled != nil {
			state.AdvancedOptions.ClientIsolationEnabled = types.BoolValue(*out.AdvancedOptions.ClientIsolationEnabled)
		} else {
			state.AdvancedOptions.ClientIsolationEnabled = types.BoolNull()
		}
	} else {
		state.AdvancedOptions = nil
	}

	resp.State.Set(ctx, &state)
}

func (r *WLANResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("provider not configured", "missing API client")
		return
	}
	var plan WLANModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	q := url.Values{}
	q.Set("serviceTicket", r.client.ServiceTicket)
	endpoint := fmt.Sprintf("%s/wsg/api/public/%s/rkszones/%s/wlans/%s?%s",
		r.client.BaseURL, r.client.APIVersion, plan.ZoneID.ValueString(), plan.ID.ValueString(), q.Encode())
	payload := buildCreateWLANReq(&plan) // same shape for PUT in most versions
	body, _ := json.Marshal(payload)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(body))
	if err != nil {
		resp.Diagnostics.AddError("update failed", redacted(err))
		return
	}
	httpReq.Header.Set("Content-Type", "application/json;charset=UTF-8")

	httpResp, err := r.client.HTTP.Do(httpReq)
	if err != nil {
		resp.Diagnostics.AddError("update failed", redacted(err))
		return
	}
	defer func() {
		if cerr := httpResp.Body.Close(); cerr != nil {
			resp.Diagnostics.AddWarning("response close failed", redacted(cerr))
		}
	}()

	if httpResp.StatusCode < 200 || httpResp.StatusCode > 299 {
		bodyBytes, _ := io.ReadAll(httpResp.Body)
		resp.Diagnostics.AddError("update failed", fmt.Sprintf("status %d: %s", httpResp.StatusCode, redactString(string(bodyBytes))))
		return
	}
	drainBody(httpResp.Body)

	var state WLANModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.GroupID.Equal(state.GroupID) {
		groupID, err := r.client.placeWLANInGroup(ctx, plan.ZoneID.ValueString(), plan.ID.ValueString(), state.GroupID.ValueString(), plan.GroupID)
		if err != nil {
			resp.Diagnostics.AddError("move WLAN to group failed", redacted(err))
			return
		}
		plan.GroupID = groupID
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *WLANResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("provider not configured", "missing API client")
		return
	}
	var state WLANModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	q := url.Values{}
	q.Set("serviceTicket", r.client.ServiceTicket)
	endpoint := fmt.Sprintf("%s/wsg/api/public/%s/rkszones/%s/wlans/%s?%s",
		r.client.BaseURL, r.client.APIVersion, state.ZoneID.ValueString(), state.ID.ValueString(), q.Encode())

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		resp.Diagnostics.AddError("delete failed", redacted(err))
		return
	}
	httpReq.Header.Set("Content-Type", "application/json;charset=UTF-8")

	httpResp, err := r.client.HTTP.Do(httpReq)
	if err != nil {
		resp.Diagnostics.AddError("delete failed", redacted(err))
		return
	}
	defer func() {
		if cerr := httpResp.Body.Close(); cerr != nil {
			resp.Diagnostics.AddWarning("response close failed", redacted(cerr))
		}
	}()

	// 404 on delete is typically safe to treat as "already gone".
	if httpResp.StatusCode >= 400 && httpResp.StatusCode != http.StatusNotFound {
		bodyBytes, _ := io.ReadAll(httpResp.Body)
		resp.Diagnostics.AddError("delete failed", fmt.Sprintf("status %d: %s", httpResp.StatusCode, redactString(string(bodyBytes))))
		return
	}
	drainBody(httpResp.Body)
}
