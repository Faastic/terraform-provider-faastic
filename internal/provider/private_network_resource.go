// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() { registerResource(NewPrivateNetworkResource) }

var (
	_ resource.Resource                = (*privateNetworkResource)(nil)
	_ resource.ResourceWithConfigure   = (*privateNetworkResource)(nil)
	_ resource.ResourceWithImportState = (*privateNetworkResource)(nil)
)

// cidrRe is an IPv4 network in CIDR notation; the API checks the range.
var cidrRe = regexp.MustCompile(`^(\d{1,3}\.){3}\d{1,3}/\d{1,2}$`)

// NewPrivateNetworkResource returns the faastic_private_network resource.
func NewPrivateNetworkResource() resource.Resource { return &privateNetworkResource{} }

type privateNetworkResource struct{ pd *providerData }

type privateNetworkModel struct {
	ID      types.String `tfsdk:"id"`
	Name    types.String `tfsdk:"name"`
	CIDR    types.String `tfsdk:"cidr"`
	VLANTag types.Int64  `tfsdk:"vlan_tag"`
}

func (r *privateNetworkResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_private_network"
}

func (r *privateNetworkResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A private network (VLAN) between servers and managed databases of the organization. Free.\n\n" +
			"The platform picks the location; a service can only join a network in its own location. Renaming is done " +
			"in place; the range cannot change: a change of `cidr` replaces the network, which needs every " +
			"attachment removed first. Destroying a network that still has members fails.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, MarkdownDescription: "Network UUID.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Name, at most 60 characters. Changing it replaces the network.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 60), noSurroundingSpace()},
			},
			"cidr": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Private IPv4 range (10.0.0.0/8, 172.16.0.0/12 or 192.168.0.0/16) between /16 and " +
					"/28, written as its network address, e.g. `10.20.0.0/24`. Changing it replaces the network.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringvalidator.RegexMatches(cidrRe, "must be an IPv4 range such as 10.20.0.0/24")},
			},
			"vlan_tag": schema.Int64Attribute{
				Computed: true, MarkdownDescription: "The VLAN tag the platform assigned.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *privateNetworkResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func networkToModel(n *client.PrivateNetwork) privateNetworkModel {
	return privateNetworkModel{
		ID: types.StringValue(n.ID), Name: types.StringValue(n.Name),
		CIDR: types.StringValue(n.CIDR), VLANTag: types.Int64Value(n.VLANTag),
	}
}

func (r *privateNetworkResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan privateNetworkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	n, err := r.pd.client.CreateNetwork(ctx, plan.Name.ValueString(), plan.CIDR.ValueString())
	if err != nil {
		addAPIError(&resp.Diagnostics, "create private network "+plan.Name.ValueString(), "faastic_private_network", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, networkToModel(n))...)
}

func (r *privateNetworkResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st privateNetworkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	n, err := r.pd.client.GetNetwork(ctx, st.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read private network "+st.ID.ValueString(), "faastic_private_network", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, networkToModel(n))...)
}

// Update renames the network (PATCH /networks/{id}, platform PR #131);
// every other argument replaces it.
func (r *privateNetworkResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st privateNetworkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	n, err := r.pd.client.RenameNetwork(ctx, st.ID.ValueString(), plan.Name.ValueString())
	if err != nil {
		addAPIError(&resp.Diagnostics, "rename private network "+st.Name.ValueString(), "faastic_private_network", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, networkToModel(n))...)
}

func (r *privateNetworkResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st privateNetworkModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.pd.client.DeleteNetwork(ctx, st.ID.ValueString()); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "delete private network "+st.Name.ValueString(), "faastic_private_network", err)
	}
}

func (r *privateNetworkResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := parseImportID("faastic_private_network", req.ID, 1)
	if err != nil {
		addImportIDError(&resp.Diagnostics, "faastic_private_network", req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
}
