// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() { registerResource(NewFirewallResource) }

var (
	_ resource.Resource                = (*firewallResource)(nil)
	_ resource.ResourceWithConfigure   = (*firewallResource)(nil)
	_ resource.ResourceWithImportState = (*firewallResource)(nil)
)

// maxFirewallRules is the API's MAX_TEMPLATE_RULES.
const maxFirewallRules = 50

// firewallRuleAttrTypes is the object type of one rule.
var firewallRuleAttrTypes = map[string]attr.Type{
	"action":   types.StringType,
	"protocol": types.StringType,
	"port":     types.StringType,
	"source":   types.StringType,
	"comment":  types.StringType,
}

// NewFirewallResource returns the faastic_firewall resource.
func NewFirewallResource() resource.Resource { return &firewallResource{} }

type firewallResource struct{ pd *providerData }

type firewallModel struct {
	ID         types.String `tfsdk:"id"`
	Name       types.String `tfsdk:"name"`
	Rules      types.List   `tfsdk:"rules"`
	ServiceIDs types.Set    `tfsdk:"service_ids"`
}

type firewallRuleModel struct {
	Action   types.String `tfsdk:"action"`
	Protocol types.String `tfsdk:"protocol"`
	Port     types.String `tfsdk:"port"`
	Source   types.String `tfsdk:"source"`
	Comment  types.String `tfsdk:"comment"`
}

func (r *firewallResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_firewall"
}

// firewallRuleSchema is the nested object of `rules`.
func firewallRuleSchema() schema.NestedAttributeObject {
	return schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
		"action": schema.StringAttribute{
			Required: true, MarkdownDescription: "`ACCEPT`, `DROP` or `REJECT`.",
			Validators: []validator.String{stringvalidator.OneOf("ACCEPT", "DROP", "REJECT")},
		},
		"protocol": schema.StringAttribute{
			Optional: true, MarkdownDescription: "`tcp`, `udp` or `icmp`. Unset: every protocol.",
			Validators: []validator.String{stringvalidator.OneOf("tcp", "udp", "icmp")},
		},
		"port": schema.StringAttribute{
			Optional: true, MarkdownDescription: "Destination port or range, e.g. `443` or `8000:8100` (at most 11 characters).",
			Validators: []validator.String{stringvalidator.LengthBetween(1, 11)},
		},
		"source": schema.StringAttribute{
			Optional: true, MarkdownDescription: "Source address or CIDR, IPv4 or IPv6 (at most 43 characters). Unset: anywhere.",
			Validators: []validator.String{stringvalidator.LengthBetween(1, 43)},
		},
		"comment": schema.StringAttribute{
			Optional: true, MarkdownDescription: "Free text, at most 51 characters.",
			Validators: []validator.String{stringvalidator.LengthBetween(1, 51), noSurroundingSpace()},
		},
	}}
}

func (r *firewallResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A firewall: an ordered list of inbound rules that can be applied to several servers " +
			"with `faastic_firewall_attachment`. Free.\n\n" +
			"A change of the rules reaches every server the firewall is applied to. Destroying the firewall removes " +
			"its rules from those servers first.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, MarkdownDescription: "Firewall UUID.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Name, at most 60 characters.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 60), noSurroundingSpace()},
			},
			"rules": schema.ListNestedAttribute{
				Optional: true,
				MarkdownDescription: "Inbound rules in order, first match wins; at most 50. Unset or empty: no rules " +
					"(the server's own default policy applies).",
				NestedObject: firewallRuleSchema(),
				Validators:   []validator.List{listvalidator.SizeAtMost(maxFirewallRules)},
			},
			"service_ids": schema.SetAttribute{
				Computed: true, ElementType: types.StringType,
				MarkdownDescription: "The servers the firewall is applied to, by any means (Terraform, portal or API).",
			},
		},
	}
}

func (r *firewallResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// rulesFromModel converts the planned rules to the API form.
func rulesFromModel(ctx context.Context, l types.List) ([]client.FirewallRule, error) {
	if l.IsNull() || l.IsUnknown() {
		return []client.FirewallRule{}, nil
	}
	var ms []firewallRuleModel
	if d := l.ElementsAs(ctx, &ms, false); d.HasError() {
		return nil, errFromDiags(d)
	}
	out := make([]client.FirewallRule, len(ms))
	for i, m := range ms {
		out[i] = client.FirewallRule{
			Action: m.Action.ValueString(), Proto: m.Protocol.ValueString(), DPort: m.Port.ValueString(),
			Source: m.Source.ValueString(), Comment: m.Comment.ValueString(),
		}
	}
	return out, nil
}

// rulesToList converts API rules; nullWhenEmpty keeps an unset `rules` null.
func rulesToList(rules []client.FirewallRule, nullWhenEmpty bool) types.List {
	objType := types.ObjectType{AttrTypes: firewallRuleAttrTypes}
	if len(rules) == 0 && nullWhenEmpty {
		return types.ListNull(objType)
	}
	elems := make([]attr.Value, len(rules))
	for i, ru := range rules {
		elems[i] = types.ObjectValueMust(firewallRuleAttrTypes, map[string]attr.Value{
			"action":   types.StringValue(ru.Action),
			"protocol": stringOrNull(ru.Proto),
			"port":     stringOrNull(ru.DPort),
			"source":   stringOrNull(ru.Source),
			"comment":  stringOrNull(ru.Comment),
		})
	}
	return types.ListValueMust(objType, elems)
}

func firewallServiceIDs(fw *client.Firewall) types.Set {
	ids := make([]string, 0, len(fw.Servers))
	for _, s := range fw.Servers {
		ids = append(ids, s.ServiceID)
	}
	sort.Strings(ids)
	v, _ := types.SetValueFrom(context.Background(), types.StringType, ids)
	return v
}

func (r *firewallResource) toModel(fw *client.Firewall, rulesNull bool) firewallModel {
	return firewallModel{
		ID: types.StringValue(fw.ID), Name: types.StringValue(fw.Name),
		Rules: rulesToList(fw.Rules, rulesNull), ServiceIDs: firewallServiceIDs(fw),
	}
}

func (r *firewallResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan firewallModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	rules, err := rulesFromModel(ctx, plan.Rules)
	if err != nil {
		resp.Diagnostics.AddError("Invalid rules", err.Error())
		return
	}
	fw, err := r.pd.client.CreateFirewall(ctx, plan.Name.ValueString(), rules)
	if err != nil {
		addAPIError(&resp.Diagnostics, "create firewall "+plan.Name.ValueString(), "faastic_firewall", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, r.toModel(fw, plan.Rules.IsNull()))...)
}

func (r *firewallResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st firewallModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	fw, err := r.pd.client.GetFirewall(ctx, st.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read firewall "+st.ID.ValueString(), "faastic_firewall", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, r.toModel(fw, st.Rules.IsNull()))...)
}

func (r *firewallResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st firewallModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	rules, err := rulesFromModel(ctx, plan.Rules)
	if err != nil {
		resp.Diagnostics.AddError("Invalid rules", err.Error())
		return
	}
	unlock := r.pd.locks.Lock("firewall:" + strings.ToLower(st.ID.ValueString()))
	defer unlock()
	fw, err := r.pd.client.UpdateFirewall(ctx, st.ID.ValueString(), plan.Name.ValueString(), rules)
	if err != nil {
		addAPIError(&resp.Diagnostics, "update firewall "+st.Name.ValueString(), "faastic_firewall", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, r.toModel(fw, plan.Rules.IsNull()))...)
}

func (r *firewallResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st firewallModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	unlock := r.pd.locks.Lock("firewall:" + strings.ToLower(st.ID.ValueString()))
	defer unlock()
	if err := r.pd.client.DeleteFirewall(ctx, st.ID.ValueString()); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "delete firewall "+st.Name.ValueString(), "faastic_firewall", err)
	}
}

func (r *firewallResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := parseImportID("faastic_firewall", req.ID, 1)
	if err != nil {
		addImportIDError(&resp.Diagnostics, "faastic_firewall", req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
	// An imported firewall with rules shows them; one without reads as unset.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("rules"),
		types.ListNull(types.ObjectType{AttrTypes: firewallRuleAttrTypes}))...)
}
