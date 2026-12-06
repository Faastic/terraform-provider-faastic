// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() { registerResource(NewS3StorageResource) }

var (
	_ resource.Resource                = (*s3StorageResource)(nil)
	_ resource.ResourceWithConfigure   = (*s3StorageResource)(nil)
	_ resource.ResourceWithImportState = (*s3StorageResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*s3StorageResource)(nil)
)

var s3Kind = billableKind{
	noun: "S3 storage instance", resourceType: "faastic_s3_storage", productType: "object_storage",
	serviceTypes: []string{"object_storage"}, example: "s3-250",
	renamable: true, planChangeable: true,
}

// NewS3StorageResource returns the faastic_s3_storage resource.
func NewS3StorageResource() resource.Resource { return &s3StorageResource{} }

type s3StorageResource struct{ pd *providerData }

type s3StorageModel struct {
	billableBase
	dataAccess
	NetworkID       types.String `tfsdk:"network_id"`
	Host            types.String `tfsdk:"host"`
	Port            types.Int64  `tfsdk:"port"`
	Region          types.String `tfsdk:"region"`
	PrivateAddress  types.String `tfsdk:"private_address"`
	PublicAddress   types.String `tfsdk:"public_address"`
	AccessKeyID     types.String `tfsdk:"access_key_id"`
	SecretAccessKey types.String `tfsdk:"secret_access_key"`
	CACertificate   types.String `tfsdk:"ca_certificate"`
	State           types.String `tfsdk:"state"`
	InSync          types.Bool   `tfsdk:"in_sync"`
}

func (r *s3StorageResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_s3_storage"
}

func (r *s3StorageResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	a := billableAttributes(s3Kind)
	dataAccessAttributes(a, "S3 endpoint")
	computed := func(d string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: d}
	}
	a["host"] = schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "S3 endpoint host (private first)."}
	a["port"] = schema.Int64Attribute{Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
		MarkdownDescription: "S3 endpoint port."}
	a["region"] = schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "S3 region name to configure in clients."}
	a["private_address"] = computed("Address on `network_id`.")
	a["public_address"] = computed("Public address, when `public_access` is on.")
	a["access_key_id"] = schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "Admin access key id."}
	a["secret_access_key"] = schema.StringAttribute{Computed: true, Sensitive: true, PlanModifiers: keep,
		MarkdownDescription: "Admin secret key. Stored in the state as a sensitive value; per-application keys: `faastic_database_user`."}
	a["ca_certificate"] = computed("PEM CA bundle to verify the endpoint's TLS certificate.")
	a["state"] = computed("Instance state, e.g. `available`.")
	a["in_sync"] = schema.BoolAttribute{Computed: true, MarkdownDescription: "The configuration has reached the instance."}
	resp.Schema = schema.Schema{
		MarkdownDescription: billableDescription(s3Kind, "An S3-compatible object storage instance.") +
			"\n\nBuckets: `faastic_database_db`; access keys with bucket grants: `faastic_database_user` (both take this " +
			"instance's id as `database_id`).",
		Attributes: a,
	}
}

func (r *s3StorageResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *s3StorageResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	var sb, pb *billableBase
	if !req.State.Raw.IsNull() {
		var st s3StorageModel
		resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
		sb = &st.billableBase
	}
	if !req.Plan.Raw.IsNull() {
		var plan s3StorageModel
		resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
		pb = &plan.billableBase
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if pid := billablePlan(ctx, r.pd, &resp.Diagnostics, s3Kind, sb, pb, len(resp.RequiresReplace) > 0); pid != "" {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("product_id"), pid)...)
	}
}

func (m *s3StorageModel) nullUnknowns() {
	m.billableBase.nullUnknowns()
	m.dataAccess.nullUnknowns()
	for _, v := range []*types.String{&m.NetworkID, &m.Host, &m.Region, &m.PrivateAddress, &m.PublicAddress, &m.AccessKeyID,
		&m.SecretAccessKey, &m.CACertificate, &m.State} {
		if v.IsUnknown() {
			*v = types.StringNull()
		}
	}
	if m.Port.IsUnknown() {
		m.Port = types.Int64Null()
	}
	if m.InSync.IsUnknown() {
		m.InSync = types.BoolNull()
	}
}

func (r *s3StorageResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan s3StorageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()
	id := orderBillable(ctx, r.pd, &resp.Diagnostics, s3Kind, &plan.billableBase, func(in *client.OrderInput) {
		in.NetworkID = plan.NetworkID.ValueString()
	})
	if id == "" {
		return
	}
	fail := func() {
		m := plan
		m.nullUnknowns()
		resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
	}
	for _, wait := range []func(context.Context, *providerData, string) error{waitProvisioned, waitDataReady} {
		if err := wait(ctx, r.pd, id); err != nil {
			addAPIError(&resp.Diagnostics, "wait for S3 storage "+plan.Name.ValueString(), s3Kind.resourceType, err)
			fail()
			return
		}
	}
	if r.apply(ctx, &resp.Diagnostics, id, nil, &plan); resp.Diagnostics.HasError() {
		fail()
		return
	}
	if r.read(ctx, &resp.Diagnostics, &plan); resp.Diagnostics.HasError() {
		fail()
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *s3StorageResource) apply(ctx context.Context, diags *diag.Diagnostics, id string, st, plan *s3StorageModel) {
	var sb *billableBase
	var sa *dataAccess
	if st != nil {
		sb, sa = &st.billableBase, &st.dataAccess
	}
	applyBillableSettings(ctx, r.pd, diags, s3Kind, id, sb, &plan.billableBase)
	if diags.HasError() {
		return
	}
	cur, err := r.pd.client.GetDataInstance(ctx, id)
	if err != nil {
		addAPIError(diags, "read S3 storage "+id, s3Kind.resourceType, err)
		return
	}
	applyDataAccess(ctx, r.pd, diags, s3Kind.resourceType, id, sa, plan.dataAccess, cur)
}

func (r *s3StorageResource) read(ctx context.Context, diags *diag.Diagnostics, m *s3StorageModel) {
	rt := s3Kind.resourceType
	svc := readBillable(ctx, r.pd, diags, s3Kind, &m.billableBase)
	if diags.HasError() {
		return
	}
	if svc == nil {
		m.ID = types.StringNull()
		return
	}
	id := m.ID.ValueString()
	inst, err := r.pd.client.GetDataInstance(ctx, id)
	if err != nil {
		if svc.Status != "active" {
			m.nullUnknowns()
			return
		}
		addAPIError(diags, "read S3 storage "+id, rt, err)
		return
	}
	readDataAccess(&m.dataAccess, inst)
	m.NetworkID, m.PrivateAddress, m.PublicAddress = types.StringNull(), types.StringNull(), types.StringNull()
	if p := inst.Endpoints.Private; p != nil {
		m.NetworkID, m.PrivateAddress = types.StringValue(strings.ToLower(p.Network.ID)), stringOrNull(p.Address)
	}
	if p := inst.Endpoints.Public; p != nil {
		m.PublicAddress = stringOrNull(p.Address)
	}
	m.Region, m.State, m.InSync = stringOrNull(inst.Region), types.StringValue(inst.State), types.BoolValue(inst.InSync)
	m.Host, m.Port = stringOrNull(firstNonEmpty(m.PrivateAddress.ValueString(), m.PublicAddress.ValueString(), inst.Endpoints.IPv4)), types.Int64Null()
	if len(inst.Endpoints.Ports) > 0 {
		m.Port = types.Int64Value(inst.Endpoints.Ports[0])
	}
	conn, err := r.pd.client.GetDataConnection(ctx, id)
	if err != nil {
		addAPIError(diags, "read the connection details of S3 storage "+id, rt, err)
		return
	}
	m.CACertificate = stringOrNull(conn.CAPem)
	if c := firstConn(conn); c != nil {
		m.Host = stringOrNull(c.Host)
		if c.Port > 0 {
			m.Port = types.Int64Value(c.Port)
		}
	}
	if inst.State == client.DataStateAvailable {
		creds, err := r.pd.client.GetDataAdminCredentials(ctx, id)
		if err != nil {
			addAPIError(diags, "read the admin key of S3 storage "+id, rt, err)
			return
		}
		m.AccessKeyID, m.SecretAccessKey = stringOrNull(creds.User), stringOrNull(creds.Secret)
	} else {
		m.nullUnknowns()
	}
}

func (r *s3StorageResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st s3StorageModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &resp.Diagnostics, &st)
	if resp.Diagnostics.HasError() {
		return
	}
	if st.ID.IsNull() {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

func (r *s3StorageResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st s3StorageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := st.ID.ValueString()
	unlock := r.pd.locks.Lock("service:" + id)
	defer unlock()
	r.apply(ctx, &resp.Diagnostics, id, &st, &plan)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = st.ID
	r.read(ctx, &resp.Diagnostics, &plan)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.ID.IsNull() {
		resp.Diagnostics.AddError("S3 storage gone", "S3 storage "+id+" disappeared while it was being changed.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *s3StorageResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st s3StorageModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	deleteBillable(ctx, r.pd, &resp.Diagnostics, s3Kind, &st.billableBase)
}

func (r *s3StorageResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := parseImportID(s3Kind.resourceType, req.ID, 1)
	if err != nil {
		addImportIDError(&resp.Diagnostics, s3Kind.resourceType, req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
}
