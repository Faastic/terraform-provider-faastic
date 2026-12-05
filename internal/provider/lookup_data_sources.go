// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

// Lookups of existing objects by name or id: faastic_dns_zone,
// faastic_private_network and faastic_firewall.

func init() {
	registerDataSource(func() datasource.DataSource { return &dnsZoneDataSource{} })
	registerDataSource(func() datasource.DataSource { return &privateNetworkDataSource{} })
	registerDataSource(func() datasource.DataSource { return &firewallDataSource{} })
}

type lookupDS struct{ pd *providerData }

func (d *lookupDS) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *lookupDS) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name"))}
}

func idNameAttrs(kind string) map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id":   schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: kind + " UUID."},
		"name": schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Exact name."},
	}
}

func readIDName(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) (id, name types.String) {
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("name"), &name)...)
	return id, name
}

func matchesIDName(id, name types.String, gotID, gotName string) bool {
	return (!id.IsNull() && eqID(gotID, id.ValueString())) || (!name.IsNull() && gotName == name.ValueString())
}

// ---------------------------------------------------------------- faastic_dns_zone

type dnsZoneDataSource struct{ lookupDS }

func (d *dnsZoneDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dns_zone"
}

func (d *dnsZoneDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	a := idNameAttrs("Zone")
	a["name"] = schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Zone apex, e.g. `example.com`."}
	a["project_id"] = schema.StringAttribute{Computed: true, MarkdownDescription: "Project UUID."}
	a["dnssec"] = schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether DNSSEC signing is switched on."}
	a["domain_service_id"] = schema.StringAttribute{Computed: true, MarkdownDescription: "The domain service the zone belongs to."}
	resp.Schema = schema.Schema{MarkdownDescription: "An existing DNS zone, by `name` or `id`.", Attributes: a}
}

func (d *dnsZoneDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	id, name := readIDName(ctx, req, resp)
	if resp.Diagnostics.HasError() {
		return
	}
	zones, err := d.pd.client.ListDNSZones(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list DNS zones", "", err)
		return
	}
	var hits []client.DNSZone
	for _, z := range zones {
		if matchesIDName(id, name, z.ID, z.Name) {
			hits = append(hits, z)
		}
	}
	if !oneMatch(&resp.Diagnostics, "DNS zone", id.ValueString()+name.ValueString(), len(hits)) {
		return
	}
	z := hits[0]
	for k, v := range map[string]any{
		"id": types.StringValue(z.ID), "name": types.StringValue(z.Name), "project_id": stringOrNull(z.ProjectID),
		"dnssec": types.BoolValue(z.DNSSEC), "domain_service_id": stringOrNull(z.ServiceID),
	} {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(k), v)...)
	}
}

// ---------------------------------------------------------------- faastic_private_network

type privateNetworkDataSource struct{ lookupDS }

func (d *privateNetworkDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_private_network"
}

func (d *privateNetworkDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	a := idNameAttrs("Network")
	a["cidr"] = schema.StringAttribute{Computed: true, MarkdownDescription: "IPv4 range."}
	a["vlan_tag"] = schema.Int64Attribute{Computed: true, MarkdownDescription: "VLAN tag."}
	a["members"] = schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The attached services.",
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"service_id": schema.StringAttribute{Computed: true, MarkdownDescription: "Service UUID."},
			"address":    schema.StringAttribute{Computed: true, MarkdownDescription: "Address in the network."},
			"nic":        schema.StringAttribute{Computed: true, MarkdownDescription: "Network interface in the service."},
		}}}
	resp.Schema = schema.Schema{MarkdownDescription: "An existing private network, by `name` or `id`.", Attributes: a}
}

type networkDataModel struct {
	ID      types.String         `tfsdk:"id"`
	Name    types.String         `tfsdk:"name"`
	CIDR    types.String         `tfsdk:"cidr"`
	VLANTag types.Int64          `tfsdk:"vlan_tag"`
	Members []networkMemberModel `tfsdk:"members"`
}

type networkMemberModel struct {
	ServiceID types.String `tfsdk:"service_id"`
	Address   types.String `tfsdk:"address"`
	NIC       types.String `tfsdk:"nic"`
}

func (d *privateNetworkDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	id, name := readIDName(ctx, req, resp)
	if resp.Diagnostics.HasError() {
		return
	}
	nets, err := d.pd.client.ListNetworks(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list private networks", "", err)
		return
	}
	var hits []client.PrivateNetwork
	for _, n := range nets {
		if matchesIDName(id, name, n.ID, n.Name) {
			hits = append(hits, n)
		}
	}
	if !oneMatch(&resp.Diagnostics, "private network", id.ValueString()+name.ValueString(), len(hits)) {
		return
	}
	n := hits[0]
	m := networkDataModel{ID: types.StringValue(n.ID), Name: types.StringValue(n.Name), CIDR: types.StringValue(n.CIDR),
		VLANTag: types.Int64Value(n.VLANTag), Members: []networkMemberModel{}}
	for _, mem := range n.Members {
		m.Members = append(m.Members, networkMemberModel{ServiceID: types.StringValue(mem.ServiceID),
			Address: types.StringValue(mem.Address), NIC: types.StringValue(mem.NIC)})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// ---------------------------------------------------------------- faastic_firewall

type firewallDataSource struct{ lookupDS }

func (d *firewallDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_firewall"
}

func (d *firewallDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	a := idNameAttrs("Firewall")
	ruleAttrs := map[string]schema.Attribute{}
	for k := range firewallRuleAttrTypes {
		ruleAttrs[k] = schema.StringAttribute{Computed: true}
	}
	ruleAttrs["action"] = schema.StringAttribute{Computed: true, MarkdownDescription: "`ACCEPT`, `DROP` or `REJECT`."}
	ruleAttrs["protocol"] = schema.StringAttribute{Computed: true, MarkdownDescription: "`tcp`, `udp`, `icmp`, or null for every protocol."}
	ruleAttrs["port"] = schema.StringAttribute{Computed: true, MarkdownDescription: "Destination port or range."}
	ruleAttrs["source"] = schema.StringAttribute{Computed: true, MarkdownDescription: "Source address or CIDR."}
	ruleAttrs["comment"] = schema.StringAttribute{Computed: true, MarkdownDescription: "Comment."}
	a["rules"] = schema.ListNestedAttribute{Computed: true, MarkdownDescription: "Inbound rules in order.",
		NestedObject: schema.NestedAttributeObject{Attributes: ruleAttrs}}
	a["service_ids"] = schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Servers it is applied to."}
	resp.Schema = schema.Schema{MarkdownDescription: "An existing firewall, by `name` or `id`.", Attributes: a}
}

func (d *firewallDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	id, name := readIDName(ctx, req, resp)
	if resp.Diagnostics.HasError() {
		return
	}
	fws, err := d.pd.client.ListFirewalls(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list firewalls", "", err)
		return
	}
	var hits []client.Firewall
	for _, f := range fws {
		if matchesIDName(id, name, f.ID, f.Name) {
			hits = append(hits, f)
		}
	}
	if !oneMatch(&resp.Diagnostics, "firewall", id.ValueString()+name.ValueString(), len(hits)) {
		return
	}
	f := hits[0]
	m := firewallModel{ID: types.StringValue(f.ID), Name: types.StringValue(f.Name),
		Rules: rulesToList(f.Rules, false), ServiceIDs: firewallServiceIDs(&f)}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
