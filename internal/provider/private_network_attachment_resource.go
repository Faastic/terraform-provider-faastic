// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() { registerResource(NewPrivateNetworkAttachmentResource) }

var (
	_ resource.Resource                = (*privateNetworkAttachmentResource)(nil)
	_ resource.ResourceWithConfigure   = (*privateNetworkAttachmentResource)(nil)
	_ resource.ResourceWithImportState = (*privateNetworkAttachmentResource)(nil)
)

// NewPrivateNetworkAttachmentResource returns the faastic_private_network_attachment resource.
func NewPrivateNetworkAttachmentResource() resource.Resource {
	return &privateNetworkAttachmentResource{}
}

type privateNetworkAttachmentResource struct{ pd *providerData }

type networkAttachmentModel struct {
	ID        types.String `tfsdk:"id"`
	NetworkID types.String `tfsdk:"network_id"`
	ServiceID types.String `tfsdk:"service_id"`
	Address   types.String `tfsdk:"address"`
	NIC       types.String `tfsdk:"nic"`
}

func (r *privateNetworkAttachmentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_private_network_attachment"
}

func (r *privateNetworkAttachmentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Connects a server or managed database to a `faastic_private_network`. Free.\n\n" +
			"Only active servers (`vps`), managed databases and S3 storage in the network's location can join. " +
			"The platform assigns the address; it cannot be chosen.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, MarkdownDescription: "`<network_id>/<service_id>`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"network_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "The network's UUID.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{uuidValidator()},
			},
			"service_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "UUID of the server or managed database.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{uuidValidator()},
			},
			"address": schema.StringAttribute{
				Computed: true, MarkdownDescription: "The service's address in the network.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"nic": schema.StringAttribute{
				Computed: true, MarkdownDescription: "The network interface inside the service (e.g. `net1`).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *privateNetworkAttachmentResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *privateNetworkAttachmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan networkAttachmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	nid, sid := strings.ToLower(plan.NetworkID.ValueString()), strings.ToLower(plan.ServiceID.ValueString())
	unlock := r.pd.locks.Lock("network:" + nid)
	defer unlock()
	mem, err := r.pd.client.AttachToNetwork(ctx, nid, sid)
	if err != nil {
		addAPIError(&resp.Diagnostics, "attach service "+sid+" to network "+nid, "faastic_private_network_attachment", err)
		return
	}
	plan.ID = types.StringValue(nid + "/" + sid)
	plan.Address = types.StringValue(mem.Address)
	plan.NIC = types.StringValue(mem.NIC)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *privateNetworkAttachmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st networkAttachmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	n, err := r.pd.client.GetNetwork(ctx, st.NetworkID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read private network "+st.NetworkID.ValueString(), "faastic_private_network_attachment", err)
		return
	}
	for _, m := range n.Members {
		if strings.EqualFold(m.ServiceID, st.ServiceID.ValueString()) {
			st.ID = types.StringValue(strings.ToLower(n.ID + "/" + m.ServiceID))
			st.Address = types.StringValue(m.Address)
			st.NIC = types.StringValue(m.NIC)
			resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

// Update is never called: every argument replaces the attachment.
func (r *privateNetworkAttachmentResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Update not supported", "A network attachment cannot be changed in place. This is a bug in the provider.")
}

func (r *privateNetworkAttachmentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st networkAttachmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	unlock := r.pd.locks.Lock("network:" + strings.ToLower(st.NetworkID.ValueString()))
	defer unlock()
	err := r.pd.client.DetachFromNetwork(ctx, st.NetworkID.ValueString(), st.ServiceID.ValueString())
	if err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "detach service "+st.ServiceID.ValueString()+" from network "+st.NetworkID.ValueString(),
			"faastic_private_network_attachment", err)
	}
}

func (r *privateNetworkAttachmentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := parseImportID("faastic_private_network_attachment", req.ID, 2)
	if err != nil {
		addImportIDError(&resp.Diagnostics, "faastic_private_network_attachment", req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("network_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("service_id"), parts[1])...)
}
