// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() { registerResource(NewLBTargetResource) }

var (
	_ resource.Resource                     = (*lbTargetResource)(nil)
	_ resource.ResourceWithConfigure        = (*lbTargetResource)(nil)
	_ resource.ResourceWithImportState      = (*lbTargetResource)(nil)
	_ resource.ResourceWithConfigValidators = (*lbTargetResource)(nil)
)

// NewLBTargetResource returns the faastic_load_balancer_target resource.
func NewLBTargetResource() resource.Resource { return &lbTargetResource{} }

type lbTargetResource struct{ pd *providerData }

type lbTargetModel struct {
	ID             types.String `tfsdk:"id"`
	LoadBalancerID types.String `tfsdk:"load_balancer_id"`
	ServerID       types.String `tfsdk:"server_id"`
	IP             types.String `tfsdk:"ip"`
	Weight         types.Int64  `tfsdk:"weight"`
	Enabled        types.Bool   `tfsdk:"enabled"`
	Address        types.String `tfsdk:"address"`
}

func (r *lbTargetResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_load_balancer_target"
}

func (r *lbTargetResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A target of an existing load balancer: one of your servers, or an IP address. Free.\n\n" +
			"Every listener of the load balancer sends traffic to every enabled target, on the listener's " +
			"`destination_port`. Works on any load balancer of the organization, including one on a subscription. " +
			"Health per target is shown by `data.faastic_load_balancer`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, MarkdownDescription: "Target UUID.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"load_balancer_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "UUID of the load balancer (its service id).",
				PlanModifiers: replace, Validators: []validator.String{uuidValidator()},
			},
			"server_id": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Service UUID of one of your servers, in the load balancer's location " +
					"and with a fixed IPv4 address. Exactly one of `server_id` and `ip`.",
				PlanModifiers: replace, Validators: []validator.String{uuidValidator()},
			},
			"ip": schema.StringAttribute{
				Optional: true, MarkdownDescription: "A public IPv4 or IPv6 address outside Faastic (not loopback, link-local, " +
					"multicast or reserved, and not the load balancer itself).",
				PlanModifiers: replace,
				Validators:    []validator.String{stringvalidator.LengthAtLeast(2), ipValidator()},
			},
			"weight": schema.Int64Attribute{
				Optional: true, Computed: true, Default: int64default.StaticInt64(1),
				MarkdownDescription: "Share of traffic, 1-256. Default 1.",
				Validators:          []validator.Int64{int64validator.Between(1, 256)},
			},
			"enabled": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Whether the target receives traffic. Default `true`; `false` drains it without removing it.",
			},
			"address": schema.StringAttribute{
				Computed: true, MarkdownDescription: "The address the load balancer sends to (a server's public IPv4).",
			},
		},
	}
}

func (r *lbTargetResource) ConfigValidators(context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{resourcevalidator.ExactlyOneOf(path.MatchRoot("server_id"), path.MatchRoot("ip"))}
}

func (r *lbTargetResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func sameIP(a, b string) bool {
	x, y := net.ParseIP(a), net.ParseIP(b)
	if x == nil || y == nil {
		return strings.EqualFold(a, b)
	}
	return x.Equal(y)
}

func fillLBTarget(lbID string, t *client.LBTarget, m *lbTargetModel) {
	m.ID = types.StringValue(strings.ToLower(t.ID))
	m.LoadBalancerID = types.StringValue(strings.ToLower(lbID))
	if t.Kind == "server" {
		m.ServerID = types.StringValue(strings.ToLower(t.TargetServiceID))
		m.IP = types.StringNull()
	} else {
		m.ServerID = types.StringNull()
		// Keep the configured spelling when it is the same address.
		if m.IP.IsNull() || m.IP.IsUnknown() || !sameIP(m.IP.ValueString(), t.Address) {
			m.IP = types.StringValue(t.Address)
		}
	}
	m.Weight = types.Int64Value(t.Weight)
	m.Enabled = types.BoolValue(t.Enabled)
	m.Address = stringOrNull(t.ResolvedAddress)
}

func findLBTarget(lb *client.LoadBalancer, match func(*client.LBTarget) bool) *client.LBTarget {
	for i := range lb.Targets {
		if match(&lb.Targets[i]) {
			return &lb.Targets[i]
		}
	}
	return nil
}

func (r *lbTargetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan lbTargetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in := client.LBTargetInput{Weight: plan.Weight.ValueInt64(), Enabled: plan.Enabled.ValueBoolPointer()}
	var match func(*client.LBTarget) bool
	if !plan.ServerID.IsNull() {
		in.Kind, in.ServiceID = "server", strings.ToLower(plan.ServerID.ValueString())
		match = func(t *client.LBTarget) bool {
			return t.Kind == "server" && strings.EqualFold(t.TargetServiceID, in.ServiceID)
		}
	} else {
		in.Kind, in.Address = "ip", strings.TrimSpace(plan.IP.ValueString())
		match = func(t *client.LBTarget) bool { return t.Kind == "ip" && sameIP(t.Address, in.Address) }
	}
	lbID := plan.LoadBalancerID.ValueString()
	unlock := r.pd.locks.Lock("lb:" + strings.ToLower(lbID))
	defer unlock()
	lb, err := r.pd.client.AddLBTarget(ctx, lbID, in)
	if err != nil {
		addAPIError(&resp.Diagnostics, "add target to load balancer "+lbID, "faastic_load_balancer_target", err)
		return
	}
	t := findLBTarget(lb, match)
	if t == nil {
		resp.Diagnostics.AddError("Target not found after create",
			"The API accepted the target but did not return it. Import it with "+lbID+"/<target_uuid>.")
		return
	}
	fillLBTarget(lbID, t, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *lbTargetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st lbTargetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	lbID := st.LoadBalancerID.ValueString()
	lb, err := r.pd.client.GetLoadBalancer(ctx, lbID)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read load balancer "+lbID, "faastic_load_balancer_target", err)
		return
	}
	t := findLBTarget(lb, func(t *client.LBTarget) bool { return strings.EqualFold(t.ID, st.ID.ValueString()) })
	if t == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	fillLBTarget(lbID, t, &st)
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

func (r *lbTargetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st lbTargetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	lbID, id := st.LoadBalancerID.ValueString(), st.ID.ValueString()
	unlock := r.pd.locks.Lock("lb:" + strings.ToLower(lbID))
	defer unlock()
	lb, err := r.pd.client.UpdateLBTarget(ctx, lbID, id, client.LBTargetInput{
		Weight: plan.Weight.ValueInt64(), Enabled: plan.Enabled.ValueBoolPointer(),
	})
	if err != nil {
		addAPIError(&resp.Diagnostics, "change target "+id, "faastic_load_balancer_target", err)
		return
	}
	t := findLBTarget(lb, func(t *client.LBTarget) bool { return strings.EqualFold(t.ID, id) })
	if t == nil {
		resp.Diagnostics.AddError("Target gone", "Target "+id+" disappeared while it was being changed.")
		return
	}
	fillLBTarget(lbID, t, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *lbTargetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st lbTargetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	lbID := st.LoadBalancerID.ValueString()
	unlock := r.pd.locks.Lock("lb:" + strings.ToLower(lbID))
	defer unlock()
	if err := r.pd.client.DeleteLBTarget(ctx, lbID, st.ID.ValueString()); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "remove target "+st.ID.ValueString(), "faastic_load_balancer_target", err)
	}
}

func (r *lbTargetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := parseImportID("faastic_load_balancer_target", req.ID, 2)
	if err != nil {
		addImportIDError(&resp.Diagnostics, "faastic_load_balancer_target", req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("load_balancer_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
}
