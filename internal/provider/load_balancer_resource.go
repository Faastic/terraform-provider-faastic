// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() { registerResource(NewLoadBalancerResource) }

var (
	_ resource.Resource                = (*loadBalancerResource)(nil)
	_ resource.ResourceWithConfigure   = (*loadBalancerResource)(nil)
	_ resource.ResourceWithImportState = (*loadBalancerResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*loadBalancerResource)(nil)
)

var lbKind = billableKind{
	noun: "load balancer", resourceType: "faastic_load_balancer", productType: "load_balancer",
	serviceTypes: []string{"load_balancer"}, example: "lb-s1",
	renamable: true, planChangeable: true,
}

// NewLoadBalancerResource returns the faastic_load_balancer resource.
func NewLoadBalancerResource() resource.Resource { return &loadBalancerResource{} }

type loadBalancerResource struct{ pd *providerData }

type loadBalancerModel struct {
	billableBase
	Algorithm   types.String `tfsdk:"algorithm"`
	IPv4Address types.String `tfsdk:"ipv4_address"`
	InSync      types.Bool   `tfsdk:"in_sync"`
	ApplyError  types.String `tfsdk:"apply_error"`
	NetworkID   types.String `tfsdk:"private_network_id"`
	PrivateAddr types.String `tfsdk:"private_address"`
}

func (r *loadBalancerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_load_balancer"
}

func (r *loadBalancerResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	a := billableAttributes(lbKind)
	a["algorithm"] = schema.StringAttribute{
		Optional: true, Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		Validators:          []validator.String{stringvalidator.OneOf("round_robin", "least_connections", "source_ip")},
		MarkdownDescription: "`round_robin`, `least_connections` or `source_ip`. Unset: not managed.",
	}
	a["ipv4_address"] = schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		MarkdownDescription: "Public IPv4 address: point your DNS here."}
	a["private_network_id"] = schema.StringAttribute{
		Optional: true, Computed: true, Validators: []validator.String{uuidValidator()},
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
		MarkdownDescription: "Private network (UUID) to place the load balancer on: it joins it before its first boot and can " +
			"reach targets on their private address. Changing it replaces the load balancer. Unset: none, or the one it has.",
	}
	a["private_address"] = schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		MarkdownDescription: "Its address on the private network."}
	a["in_sync"] = schema.BoolAttribute{Computed: true, MarkdownDescription: "The configuration has reached the appliance."}
	a["apply_error"] = schema.StringAttribute{Computed: true, MarkdownDescription: "Why the last configuration push failed, if it did."}
	resp.Schema = schema.Schema{
		MarkdownDescription: billableDescription(lbKind, "A load balancer.") +
			"\n\nListeners, targets and certificates: `faastic_load_balancer_service`, `faastic_load_balancer_target`, " +
			"`faastic_load_balancer_certificate`.",
		Attributes: a,
	}
}

func (r *loadBalancerResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *loadBalancerResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	var sb, pb *billableBase
	if !req.State.Raw.IsNull() {
		var st loadBalancerModel
		resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
		sb = &st.billableBase
	}
	if !req.Plan.Raw.IsNull() {
		var plan loadBalancerModel
		resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
		pb = &plan.billableBase
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if pid := billablePlan(ctx, r.pd, &resp.Diagnostics, lbKind, sb, pb, len(resp.RequiresReplace) > 0); pid != "" {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("product_id"), pid)...)
	}
}

func (m *loadBalancerModel) nullUnknowns() {
	m.billableBase.nullUnknowns()
	for _, v := range []*types.String{&m.Algorithm, &m.IPv4Address, &m.ApplyError, &m.NetworkID, &m.PrivateAddr} {
		if v.IsUnknown() {
			*v = types.StringNull()
		}
	}
	if m.InSync.IsUnknown() {
		m.InSync = types.BoolNull()
	}
}

func (r *loadBalancerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan loadBalancerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()
	id := orderBillable(ctx, r.pd, &resp.Diagnostics, lbKind, &plan.billableBase, func(in *client.OrderInput) {
		if !plan.NetworkID.IsNull() && !plan.NetworkID.IsUnknown() {
			in.NetworkID = strings.ToLower(plan.NetworkID.ValueString())
		}
	})
	if id == "" {
		return
	}
	fail := func() {
		m := plan
		m.nullUnknowns()
		resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
	}
	if err := waitProvisioned(ctx, r.pd, id); err != nil {
		addAPIError(&resp.Diagnostics, "wait for load balancer "+plan.Name.ValueString(), lbKind.resourceType, err)
		fail()
		return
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

func (r *loadBalancerResource) apply(ctx context.Context, diags *diag.Diagnostics, id string, st, plan *loadBalancerModel) {
	var sb *billableBase
	if st != nil {
		sb = &st.billableBase
	}
	applyBillableSettings(ctx, r.pd, diags, lbKind, id, sb, &plan.billableBase)
	if diags.HasError() || plan.Algorithm.IsNull() || plan.Algorithm.IsUnknown() {
		return
	}
	if st != nil && plan.Algorithm.Equal(st.Algorithm) {
		return
	}
	if _, err := r.pd.client.SetLBAlgorithm(ctx, id, plan.Algorithm.ValueString()); err != nil {
		addAPIError(diags, "set the algorithm of load balancer "+id, lbKind.resourceType, err)
	}
}

func (r *loadBalancerResource) read(ctx context.Context, diags *diag.Diagnostics, m *loadBalancerModel) {
	svc := readBillable(ctx, r.pd, diags, lbKind, &m.billableBase)
	if diags.HasError() {
		return
	}
	if svc == nil {
		m.ID = types.StringNull()
		return
	}
	lb, err := r.pd.client.GetLoadBalancer(ctx, m.ID.ValueString())
	if err != nil {
		if svc.Status != "active" {
			m.nullUnknowns()
			return
		}
		addAPIError(diags, "read load balancer "+m.ID.ValueString(), lbKind.resourceType, err)
		return
	}
	m.Algorithm, m.IPv4Address = types.StringValue(lb.Algorithm), stringOrNull(lb.IPv4)
	m.InSync, m.ApplyError = types.BoolValue(lb.InSync), stringOrNull(lb.ApplyError)
	m.NetworkID, m.PrivateAddr = types.StringNull(), types.StringNull()
	if pn := lb.PrivateNetwork; pn != nil && pn.ID != "" {
		m.NetworkID, m.PrivateAddr = types.StringValue(strings.ToLower(pn.ID)), stringOrNull(pn.Address)
	}
}

func (r *loadBalancerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st loadBalancerModel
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

func (r *loadBalancerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st loadBalancerModel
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
		resp.Diagnostics.AddError("Load balancer gone", "Load balancer "+id+" disappeared while it was being changed.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *loadBalancerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st loadBalancerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	deleteBillable(ctx, r.pd, &resp.Diagnostics, lbKind, &st.billableBase)
}

func (r *loadBalancerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := parseImportID(lbKind.resourceType, req.ID, 1)
	if err != nil {
		addImportIDError(&resp.Diagnostics, lbKind.resourceType, req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
}
