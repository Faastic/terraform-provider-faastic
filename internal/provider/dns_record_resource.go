// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() { registerResource(NewDNSRecordResource) }

var (
	_ resource.Resource                = (*dnsRecordResource)(nil)
	_ resource.ResourceWithConfigure   = (*dnsRecordResource)(nil)
	_ resource.ResourceWithImportState = (*dnsRecordResource)(nil)
)

// dnsRecordTypes are the record types the API accepts.
var dnsRecordTypes = []string{"A", "AAAA", "CNAME", "MX", "TXT", "NS", "SRV", "CAA"}

// NewDNSRecordResource returns the faastic_dns_record resource.
func NewDNSRecordResource() resource.Resource { return &dnsRecordResource{} }

type dnsRecordResource struct{ pd *providerData }

type dnsRecordModel struct {
	ID       types.String `tfsdk:"id"`
	ZoneID   types.String `tfsdk:"zone_id"`
	Name     types.String `tfsdk:"name"`
	Type     types.String `tfsdk:"type"`
	Content  types.String `tfsdk:"content"`
	TTL      types.Int64  `tfsdk:"ttl"`
	Priority types.Int64  `tfsdk:"priority"`
	FQDN     types.String `tfsdk:"fqdn"`
}

func (r *dnsRecordResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dns_record"
}

func (r *dnsRecordResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One value of a DNS record set in a `faastic_dns_zone`. Several values of the same name " +
			"and type (e.g. two MX records) are several resources. Free.\n\n" +
			"The API treats a create of an existing name, type and content as the existing record: two resources " +
			"with the same name, type and content would share one record, and destroying one deletes it for both. " +
			"The provider refuses that create; import the existing record instead.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, MarkdownDescription: "Record UUID.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"zone_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "The zone's UUID.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{uuidValidator()},
			},
			"name": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "`@` for the apex, a label relative to the zone (`www`, `_dmarc`, `*`) or the full " +
					"name. Changing it replaces the record (the API cannot rename one); a spelling that resolves to " +
					"the same full name (`www` and `www.example.com`) only updates the state.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIf(recordNameChanged,
					"Replaces the record unless the new name resolves to the same full name.",
					"Replaces the record unless the new name resolves to the same full name.")},
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"type": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Record type, upper case: " + strings.Join(dnsRecordTypes, ", ") + ". Changing it replaces the record.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:          []validator.String{stringvalidator.OneOf(dnsRecordTypes...)},
			},
			"content": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Record value: an IPv4 address for A, IPv6 for AAAA, a hostname for CNAME and NS, " +
					"the text for TXT (without surrounding quotes).",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 4096), noSurroundingSpace()},
			},
			"ttl": schema.Int64Attribute{
				Optional: true, Computed: true, Default: int64default.StaticInt64(3600),
				MarkdownDescription: "Time to live in seconds, at least 60. Default 3600.",
				Validators:          []validator.Int64{int64validator.AtLeast(60)},
			},
			"priority": schema.Int64Attribute{
				Optional: true,
				MarkdownDescription: "Priority for MX and SRV records. The API cannot clear a priority: removing it " +
					"replaces the record.",
				Validators: []validator.Int64{int64validator.Between(0, 65535)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplaceIf(
					func(_ context.Context, req planmodifier.Int64Request, resp *int64planmodifier.RequiresReplaceIfFuncResponse) {
						resp.RequiresReplace = req.PlanValue.IsNull() && !req.StateValue.IsNull()
					},
					"Removing the priority replaces the record.", "Removing the priority replaces the record.")},
			},
			"fqdn": schema.StringAttribute{
				Computed: true, MarkdownDescription: "The full record name, lower case and without a trailing dot.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *dnsRecordResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func recordToModel(rec *client.DNSRecord, m *dnsRecordModel) {
	m.ID = types.StringValue(rec.ID)
	m.ZoneID = types.StringValue(rec.ZoneID)
	m.Type = types.StringValue(rec.Type)
	m.Content = types.StringValue(rec.Content)
	m.TTL = types.Int64Value(rec.TTL)
	if rec.Priority != nil {
		m.Priority = types.Int64Value(*rec.Priority)
	} else {
		m.Priority = types.Int64Null()
	}
	m.FQDN = types.StringValue(rec.Name)
}

func (r *dnsRecordResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan dnsRecordModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	zoneID := plan.ZoneID.ValueString()
	unlock := r.pd.locks.Lock("dnszone:" + zoneID)
	defer unlock()

	z, err := r.pd.client.GetDNSZone(ctx, zoneID)
	if err != nil {
		addAPIError(&resp.Diagnostics, "read DNS zone "+zoneID, "faastic_dns_record", err)
		return
	}
	fqdn := resolveRecordName(z.Zone.Name, plan.Name.ValueString())
	for _, ex := range z.Records {
		if ex.Name == fqdn && ex.Type == plan.Type.ValueString() && ex.Content == plan.Content.ValueString() {
			resp.Diagnostics.AddError("Resource already exists", fmt.Sprintf(
				"The zone %s already has the %s record %s with this content. To manage it with Terraform, import it:\n\n"+
					"  terraform import faastic_dns_record.<name> %s/%s", z.Zone.Name, ex.Type, fqdn, zoneID, ex.ID))
			return
		}
	}
	in := client.DNSRecordInput{
		Name: plan.Name.ValueString(), Type: plan.Type.ValueString(), Content: plan.Content.ValueString(),
		TTL: plan.TTL.ValueInt64(),
	}
	if !plan.Priority.IsNull() {
		p := plan.Priority.ValueInt64()
		in.Priority = &p
	}
	rec, err := r.pd.client.CreateDNSRecord(ctx, zoneID, in)
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("create %s record %s", in.Type, fqdn), "faastic_dns_record", err)
		return
	}
	m := plan
	recordToModel(rec, &m)
	m.Name = plan.Name
	m.Content = plan.Content
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *dnsRecordResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st dnsRecordModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	z, err := r.pd.client.GetDNSZone(ctx, st.ZoneID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read DNS zone "+st.ZoneID.ValueString(), "faastic_dns_record", err)
		return
	}
	var rec *client.DNSRecord
	for i := range z.Records {
		if strings.EqualFold(z.Records[i].ID, st.ID.ValueString()) {
			rec = &z.Records[i]
		}
	}
	if rec == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	recordToModel(rec, &st)
	// Keep the configured spelling of the name while it resolves to the same record.
	if st.Name.IsNull() || resolveRecordName(z.Zone.Name, st.Name.ValueString()) != rec.Name {
		st.Name = types.StringValue(relativeRecordName(z.Zone.Name, rec.Name))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

func (r *dnsRecordResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st dnsRecordModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in := client.DNSRecordInput{Content: plan.Content.ValueString(), TTL: plan.TTL.ValueInt64()}
	if !plan.Priority.IsNull() {
		p := plan.Priority.ValueInt64()
		in.Priority = &p
	}
	rec, err := r.pd.client.UpdateDNSRecord(ctx, st.ZoneID.ValueString(), st.ID.ValueString(), in)
	if err != nil {
		addAPIError(&resp.Diagnostics, "update DNS record "+st.FQDN.ValueString(), "faastic_dns_record", err)
		return
	}
	m := plan
	recordToModel(rec, &m)
	m.Name = plan.Name
	m.Content = plan.Content
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *dnsRecordResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st dnsRecordModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.pd.client.DeleteDNSRecord(ctx, st.ZoneID.ValueString(), st.ID.ValueString())
	if err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "delete DNS record "+st.FQDN.ValueString(), "faastic_dns_record", err)
	}
}

func (r *dnsRecordResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := parseImportID("faastic_dns_record", req.ID, 2)
	if err != nil {
		addImportIDError(&resp.Diagnostics, "faastic_dns_record", req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("zone_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
}

// recordNameChanged reports a name change that resolves to another full
// name. The zone apex is not in the plan; it is the suffix of the recorded
// fqdn under which both the old and the new spelling resolve to that fqdn.
// Without a recorded fqdn every change replaces.
func recordNameChanged(ctx context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	var fqdn types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("fqdn"), &fqdn)...)
	resp.RequiresReplace = true
	if fqdn.IsNull() || fqdn.IsUnknown() || req.PlanValue.IsUnknown() {
		return
	}
	f := fqdn.ValueString()
	for z := f; strings.Contains(z, "."); z = z[strings.Index(z, ".")+1:] {
		if resolveRecordName(z, req.StateValue.ValueString()) == f && resolveRecordName(z, req.PlanValue.ValueString()) == f {
			resp.RequiresReplace = false
			return
		}
	}
}

// relativeRecordName is the name an import writes: "@" for the apex, the
// part before ".<zone>" otherwise.
func relativeRecordName(zone, fqdn string) string {
	if fqdn == zone {
		return "@"
	}
	return strings.TrimSuffix(fqdn, "."+zone)
}
