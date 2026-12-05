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

func init() { registerResource(NewFirewallAttachmentResource) }

var (
	_ resource.Resource                = (*firewallAttachmentResource)(nil)
	_ resource.ResourceWithConfigure   = (*firewallAttachmentResource)(nil)
	_ resource.ResourceWithImportState = (*firewallAttachmentResource)(nil)
)

// NewFirewallAttachmentResource returns the faastic_firewall_attachment resource.
func NewFirewallAttachmentResource() resource.Resource { return &firewallAttachmentResource{} }

type firewallAttachmentResource struct{ pd *providerData }

type firewallAttachmentModel struct {
	ID           types.String `tfsdk:"id"`
	FirewallID   types.String `tfsdk:"firewall_id"`
	ServiceID    types.String `tfsdk:"service_id"`
	LastSyncedAt types.String `tfsdk:"last_synced_at"`
	LastError    types.String `tfsdk:"last_error"`
}

func (r *firewallAttachmentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_firewall_attachment"
}

func (r *firewallAttachmentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Applies a `faastic_firewall` to a server. Free.\n\n" +
			"Only servers (`vps` services) can carry a firewall. The rules are written to the server when the " +
			"attachment is created and whenever the firewall changes; `last_error` shows a write that failed.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, MarkdownDescription: "`<firewall_id>/<service_id>`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"firewall_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "The firewall's UUID.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{uuidValidator()},
			},
			"service_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "UUID of the server.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{uuidValidator()},
			},
			"last_synced_at": schema.StringAttribute{
				Computed: true, MarkdownDescription: "When the rules were last written to the server (RFC 3339), null before the first write.",
			},
			"last_error": schema.StringAttribute{
				Computed: true, MarkdownDescription: "Why the last write to the server failed; null when it succeeded.",
			},
		},
	}
}

func (r *firewallAttachmentResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// fill copies the server entry of fw into m; false when the server is not attached.
func fillFirewallAttachment(fw *client.Firewall, m *firewallAttachmentModel) bool {
	for _, s := range fw.Servers {
		if strings.EqualFold(s.ServiceID, m.ServiceID.ValueString()) {
			m.ID = types.StringValue(strings.ToLower(fw.ID + "/" + s.ServiceID))
			m.LastSyncedAt = stringOrNull(s.LastSyncedAt)
			m.LastError = stringOrNull(s.LastError)
			return true
		}
	}
	return false
}

func (r *firewallAttachmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan firewallAttachmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	fid, sid := plan.FirewallID.ValueString(), plan.ServiceID.ValueString()
	unlock := r.pd.locks.Lock("firewall:" + strings.ToLower(fid))
	defer unlock()
	fw, err := r.pd.client.ApplyFirewall(ctx, fid, sid)
	if err != nil {
		addAPIError(&resp.Diagnostics, "apply firewall "+fid+" to server "+sid, "faastic_firewall_attachment", err)
		return
	}
	if !fillFirewallAttachment(fw, &plan) {
		plan.ID = types.StringValue(strings.ToLower(fid + "/" + sid))
		plan.LastSyncedAt, plan.LastError = types.StringNull(), types.StringNull()
	}
	if !plan.LastError.IsNull() {
		resp.Diagnostics.AddWarning("Firewall rules not written to the server",
			"The firewall is applied to server "+sid+", but writing its rules failed: "+plan.LastError.ValueString()+
				". The platform retries; check last_error after the next refresh.")
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *firewallAttachmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st firewallAttachmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	fw, err := r.pd.client.GetFirewall(ctx, st.FirewallID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read firewall "+st.FirewallID.ValueString(), "faastic_firewall_attachment", err)
		return
	}
	if !fillFirewallAttachment(fw, &st) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

// Update is never called: every argument replaces the attachment.
func (r *firewallAttachmentResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Update not supported", "A firewall attachment cannot be changed in place. This is a bug in the provider.")
}

func (r *firewallAttachmentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st firewallAttachmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	fid := st.FirewallID.ValueString()
	unlock := r.pd.locks.Lock("firewall:" + strings.ToLower(fid))
	defer unlock()
	if _, err := r.pd.client.RemoveFirewall(ctx, fid, st.ServiceID.ValueString()); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "remove firewall "+fid+" from server "+st.ServiceID.ValueString(), "faastic_firewall_attachment", err)
	}
}

func (r *firewallAttachmentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := parseImportID("faastic_firewall_attachment", req.ID, 2)
	if err != nil {
		addImportIDError(&resp.Diagnostics, "faastic_firewall_attachment", req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("firewall_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("service_id"), parts[1])...)
}
