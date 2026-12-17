package provider

import (
	"context"
	"crypto/tls"
	"net/http"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type ProviderModel struct {
	Host               types.String `tfsdk:"host"` // e.g., https://sz.example.com:8443
	Username           types.String `tfsdk:"username"`
	Password           types.String `tfsdk:"password"`
	Domain             types.String `tfsdk:"domain"`               // e.g., "System"
	APIVersion         types.String `tfsdk:"api_version"`          // e.g., v13_1 (SZ 7.1.1)
	InsecureSkipVerify types.Bool   `tfsdk:"insecure_skip_verify"` // labs only
	TimeoutSeconds     types.Int64  `tfsdk:"timeout_seconds"`
}

type ruckusProvider struct{}

func New() provider.Provider { return &ruckusProvider{} }

func (p *ruckusProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "ruckus"
}

func (p *ruckusProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The Ruckus provider manages configuration on Ruckus SmartZone controllers through the SmartZone public REST API.",
		Attributes: map[string]schema.Attribute{
			"host": schema.StringAttribute{
				Required:    true,
				Description: "Base URL of the SmartZone controller, including scheme and port (e.g. `https://sz.example.com:8443`).",
			},
			"username": schema.StringAttribute{
				Optional:    true,
				Sensitive:   true,
				Description: "Username used to log in and obtain a service ticket.",
			},
			"password": schema.StringAttribute{
				Optional:    true,
				Sensitive:   true,
				Description: "Password used to log in and obtain a service ticket.",
			},
			"domain": schema.StringAttribute{
				Optional:    true,
				Description: "Management domain to log in to. Omit to use the controller's default domain.",
			},
			"api_version": schema.StringAttribute{
				Optional:    true,
				Description: "SmartZone public API version used in request paths. Defaults to `v13_1` (SmartZone 7.1.1).",
			},
			"insecure_skip_verify": schema.BoolAttribute{
				Optional:    true,
				Description: "Skip TLS certificate verification. Useful for controllers with self-signed certificates. Defaults to `false`.",
			},
			"timeout_seconds": schema.Int64Attribute{
				Optional:    true,
				Description: "HTTP client timeout, in seconds, for API requests. Defaults to `30`.",
			},
		},
	}
}

func (p *ruckusProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg ProviderModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}

	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: cfg.InsecureSkipVerify.ValueBool()}}
	timeout := 30 * time.Second
	if !cfg.TimeoutSeconds.IsNull() {
		timeout = time.Duration(cfg.TimeoutSeconds.ValueInt64()) * time.Second
	}
	httpClient := &http.Client{Transport: tr, Timeout: timeout}

	apiVersion := "v13_1" // reasonable default for SZ 7.1.1 (overridable). [3](https://docs.ruckuswireless.com/smartzone/7.1.1/vsze-public-api-reference-guide-711.html)
	if !cfg.APIVersion.IsNull() && !cfg.APIVersion.IsUnknown() && cfg.APIVersion.ValueString() != "" {
		apiVersion = cfg.APIVersion.ValueString()
	}

	ticket, err := LoginForServiceTicket(
		ctx, httpClient,
		cfg.Host.ValueString(), apiVersion,
		cfg.Username.ValueString(), cfg.Password.ValueString(), cfg.Domain.ValueString(),
	)
	if err != nil {
		resp.Diagnostics.AddError("Ruckus SmartZone login failed", redacted(err))
		return
	}

	client := &APIClient{
		BaseURL:       cfg.Host.ValueString(),
		APIVersion:    apiVersion,
		ServiceTicket: ticket,
		HTTP:          httpClient,
	}
	resp.DataSourceData = client
	resp.ResourceData = client
}

func (p *ruckusProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewWLANResource,
		NewWLANGroupResource,
	}
}

func (p *ruckusProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewZoneDataSource,
		NewWLANGroupDataSource,
		NewWLANDataSource,
	}
}
