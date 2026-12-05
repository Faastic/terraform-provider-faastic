// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() { registerResource(NewDNSZoneResource) }

var (
	_ resource.Resource                = (*dnsZoneResource)(nil)
	_ resource.ResourceWithConfigure   = (*dnsZoneResource)(nil)
	_ resource.ResourceWithImportState = (*dnsZoneResource)(nil)
)

// NewDNSZoneResource returns the faastic_dns_zone resource.
func NewDNSZoneResource() resource.Resource { return &dnsZoneResource{} }

type dnsZoneResource struct{ pd *providerData }

type dnsZoneModel struct {
	ID               types.String `tfsdk:"id"`
	Name             types.String `tfsdk:"name"`
	ProjectID        types.String `tfsdk:"project_id"`
	DNSSEC           types.Bool   `tfsdk:"dnssec"`
	PointNameservers types.Bool   `tfsdk:"point_nameservers"`
	DomainServiceID  types.String `tfsdk:"domain_service_id"`
	DelegatedToUs    types.Bool   `tfsdk:"delegated"`
}

func (r *dnsZoneResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dns_zone"
}

func (r *dnsZoneResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A DNS zone hosted on Faastic's nameservers. Free.\n\n" +
			"The API creates a zone only for a domain the organization has registered with Faastic " +
			"(a `domain` service); other names are refused. Destroying the zone deletes all its records.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, MarkdownDescription: "Zone UUID.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Zone apex, lower case and without a trailing dot, e.g. `example.com`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators: []validator.String{stringvalidator.RegexMatches(zoneNameRe,
					"must be a lower-case domain name without a trailing dot")},
			},
			"project_id": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "Project the zone belongs to. Default: the organization's default project. " +
					"A zone cannot move between projects: a change replaces it.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{uuidValidator()},
			},
			"dnssec": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Sign the zone with DNSSEC. Switching it on signs the zone and publishes the DS " +
					"record once the domain points at Faastic. Switching it off withdraws the DS first and unsigns " +
					"after at least 48 hours; the attribute reads `false` at once.",
			},
			"point_nameservers": schema.BoolAttribute{
				Optional: true,
				MarkdownDescription: "On create only: also point the domain's nameservers at Faastic. Ignored after " +
					"creation and not read back. A failure to point them is a warning, not an error.",
			},
			"domain_service_id": schema.StringAttribute{
				Computed: true, MarkdownDescription: "The domain service the zone belongs to.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"delegated": schema.BoolAttribute{
				Computed: true, MarkdownDescription: "Whether the domain's nameservers point at Faastic, as last seen.",
			},
		},
	}
}

func (r *dnsZoneResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// read fills m from the API; found is false on a 404.
func (r *dnsZoneResource) read(ctx context.Context, id string, m *dnsZoneModel) (found bool, err error) {
	d, err := r.pd.client.GetDNSZone(ctx, id)
	if client.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	m.ID = types.StringValue(d.Zone.ID)
	m.Name = types.StringValue(d.Zone.Name)
	m.ProjectID = stringOrNull(d.Zone.ProjectID)
	m.DNSSEC = types.BoolValue(d.Zone.DNSSEC)
	m.DomainServiceID = stringOrNull(firstNonEmpty(d.DomainServiceID, d.Zone.ServiceID))
	m.DelegatedToUs = types.BoolValue(d.DelegatedToUs)
	return true, nil
}

func (r *dnsZoneResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan dnsZoneModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in := client.DNSZoneCreate{
		Name:             plan.Name.ValueString(),
		ProjectID:        stringOr(plan.ProjectID, ""),
		DNSSEC:           plan.DNSSEC.ValueBool(),
		PointNameservers: plan.PointNameservers.ValueBool(),
	}
	z, err := r.pd.client.CreateDNSZone(ctx, in)
	if err != nil {
		addAPIError(&resp.Diagnostics, "create DNS zone "+in.Name, "faastic_dns_zone", err)
		return
	}
	if in.PointNameservers && !z.NameserversPointed {
		detail := "The zone was created, but the domain's nameservers were not pointed at Faastic"
		if z.NameserverError != "" {
			detail += ": " + z.NameserverError
		}
		resp.Diagnostics.AddWarning("Nameservers not pointed", detail+". Point them in the portal.")
	}
	m := plan
	found, err := r.read(ctx, z.ID, &m)
	if err != nil || !found {
		// Keep the zone in the state so that it is not orphaned.
		m.ID, m.Name, m.ProjectID = types.StringValue(z.ID), types.StringValue(z.Name), stringOrNull(z.ProjectID)
		m.DNSSEC, m.DomainServiceID, m.DelegatedToUs = types.BoolValue(z.DNSSEC), stringOrNull(z.ServiceID), types.BoolValue(false)
		if err != nil {
			addAPIError(&resp.Diagnostics, "read DNS zone "+in.Name, "faastic_dns_zone", err)
		}
	}
	m.PointNameservers = plan.PointNameservers
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *dnsZoneResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st dnsZoneModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	found, err := r.read(ctx, st.ID.ValueString(), &st)
	if err != nil {
		addAPIError(&resp.Diagnostics, "read DNS zone "+st.ID.ValueString(), "faastic_dns_zone", err)
		return
	}
	if !found {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

func (r *dnsZoneResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st dnsZoneModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := st.ID.ValueString()
	if plan.DNSSEC.ValueBool() != st.DNSSEC.ValueBool() {
		if err := r.pd.client.SetDNSSEC(ctx, id, plan.DNSSEC.ValueBool()); err != nil {
			addAPIError(&resp.Diagnostics, "switch DNSSEC of zone "+st.Name.ValueString(), "faastic_dns_zone", err)
			return
		}
	}
	m := plan
	found, err := r.read(ctx, id, &m)
	if err != nil {
		addAPIError(&resp.Diagnostics, "read DNS zone "+id, "faastic_dns_zone", err)
		return
	}
	if !found {
		resp.Diagnostics.AddError("DNS zone disappeared", "Zone "+id+" was deleted outside Terraform during the update.")
		return
	}
	m.PointNameservers = plan.PointNameservers
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *dnsZoneResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st dnsZoneModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.pd.client.DeleteDNSZone(ctx, st.ID.ValueString()); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "delete DNS zone "+st.Name.ValueString(), "faastic_dns_zone", err)
	}
}

func (r *dnsZoneResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := parseImportID("faastic_dns_zone", req.ID, 1)
	if err != nil {
		addImportIDError(&resp.Diagnostics, "faastic_dns_zone", req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
