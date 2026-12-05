// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func init() {
	registerDataSource(func() datasource.DataSource { return &k8sOptionsDataSource{} })
	registerDataSource(func() datasource.DataSource { return &k8sClusterDataSource{} })
}

// faastic_kubernetes_options

type k8sOptionsDataSource struct{ lookupDS }

var k8sPlanType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"id": types.StringType, "slug": types.StringType, "name": types.StringType, "node_vcpu": types.Int64Type, "node_ram_mb": types.Int64Type,
	"node_disk_gb": types.Int64Type, "included_nodes": types.Int64Type, "max_nodes": types.Int64Type, "registry_gb": types.Int64Type,
}}

var k8sVersionType = types.ObjectType{AttrTypes: map[string]attr.Type{"version": types.StringType, "default": types.BoolType}}

func (d *k8sOptionsDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return nil
}

func (d *k8sOptionsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_kubernetes_options"
}

func (d *k8sOptionsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	c := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: desc}
	}
	i := func(desc string) schema.Int64Attribute {
		return schema.Int64Attribute{Computed: true, MarkdownDescription: desc}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "What a `faastic_kubernetes_cluster` can be ordered with: plans (the node size is part of the plan), " +
			"Kubernetes versions and the default.",
		Attributes: map[string]schema.Attribute{
			"plans": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "Cluster plans.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id": c("Product UUID."), "slug": c("Short product name, for `product`."), "name": c("Plan name."),
					"node_vcpu": i("vCPUs per worker node."), "node_ram_mb": i("RAM per worker node, MB."), "node_disk_gb": i("Disk per worker node, GB."),
					"included_nodes": i("Worker nodes in the price (also the minimum)."), "max_nodes": i("Most worker nodes."),
					"registry_gb": i("Private registry size, GB."),
				}}},
			"versions": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "Orderable Kubernetes versions, newest first.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"version": c("Version, e.g. `1.33.4`."),
					"default": schema.BoolAttribute{Computed: true, MarkdownDescription: "Used when `version` is unset."},
				}}},
			"default_version": c("The default version."),
		},
	}
}

func (d *k8sOptionsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	o, err := d.pd.client.GetK8sOptions(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "read the Kubernetes options", "faastic_kubernetes_cluster", err)
		return
	}
	slugs := map[string]string{}
	if cat, err := d.pd.getCatalog(ctx); err == nil {
		for _, p := range cat.Products {
			slugs[strings.ToLower(p.ID)] = p.Slug
		}
	}
	plans := make([]attr.Value, 0, len(o.Plans))
	for _, p := range o.Plans {
		plans = append(plans, types.ObjectValueMust(k8sPlanType.AttrTypes, map[string]attr.Value{
			"id": types.StringValue(strings.ToLower(p.ID)), "slug": stringOrNull(slugs[strings.ToLower(p.ID)]), "name": types.StringValue(p.Name),
			"node_vcpu": types.Int64Value(p.Spec.NodeVCPU), "node_ram_mb": types.Int64Value(p.Spec.NodeRAMMb), "node_disk_gb": types.Int64Value(p.Spec.NodeDiskGb),
			"included_nodes": types.Int64Value(p.Spec.IncludedNodes), "max_nodes": types.Int64Value(p.Spec.MaxNodes), "registry_gb": types.Int64Value(p.Spec.RegistryGb),
		}))
	}
	def := ""
	versions := make([]attr.Value, 0, len(o.Versions))
	for _, v := range o.Versions {
		if v.State == "default" {
			def = v.Version
		}
		versions = append(versions, types.ObjectValueMust(k8sVersionType.AttrTypes, map[string]attr.Value{
			"version": types.StringValue(v.Version), "default": types.BoolValue(v.State == "default"),
		}))
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("plans"), types.ListValueMust(k8sPlanType, plans))...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("versions"), types.ListValueMust(k8sVersionType, versions))...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("default_version"), stringOrNull(def))...)
}

// faastic_kubernetes_cluster (data source)

type k8sClusterDataSource struct{ lookupDS }

func (d *k8sClusterDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return nil
}

func (d *k8sClusterDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_kubernetes_cluster"
}

func (d *k8sClusterDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	c := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: desc}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An existing Kubernetes cluster, by id or name: its endpoint, CA, version and the versions it can be upgraded to.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Cluster (service) UUID. Set `id` or `name`.",
				Validators: []validator.String{uuidValidator()}},
			"name":                     schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Cluster name. Set `id` or `name`."},
			"state":                    c("Cluster state."),
			"version":                  c("Kubernetes version."),
			"upgrades_available":       schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Versions `version` can be raised to."},
			"node_count":               schema.Int64Attribute{Computed: true, MarkdownDescription: "Worker nodes."},
			"endpoint":                 c("Kubernetes API URL."),
			"ca_certificate":           c("PEM CA of the Kubernetes API."),
			"ipv4_address":             c("Public IPv4."),
			"ipv6_address":             c("Public IPv6."),
			"hostname":                 c("Own hostname, if set."),
			"network_id":               c("Private network UUID."),
			"registry_hostname":        c("Registry name inside the cluster."),
			"registry_public_hostname": c("Registry public name."),
		},
	}
}

func (d *k8sClusterDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id, name types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("name"), &name)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if id.IsNull() == name.IsNull() {
		resp.Diagnostics.AddError("Set id or name", "Set exactly one of `id` and `name`.")
		return
	}
	cid := strings.ToLower(id.ValueString())
	if cid == "" {
		list, err := d.pd.client.ListK8sClusters(ctx)
		if err != nil {
			addAPIError(&resp.Diagnostics, "list Kubernetes clusters", "faastic_kubernetes_cluster", err)
			return
		}
		var hits []string
		for _, c := range list {
			if c.Name == name.ValueString() && c.State != "deleted" {
				hits = append(hits, strings.ToLower(c.ID))
			}
		}
		if len(hits) != 1 {
			resp.Diagnostics.AddError("Cluster not found",
				"Expected exactly one Kubernetes cluster named \""+name.ValueString()+"\", found "+strconv.Itoa(len(hits))+". Use `id`.")
			return
		}
		cid = hits[0]
	}
	c, err := d.pd.client.GetK8sCluster(ctx, cid)
	if err != nil {
		addAPIError(&resp.Diagnostics, "read cluster "+cid, "faastic_kubernetes_cluster", err)
		return
	}
	up := make([]attr.Value, 0, len(c.UpgradesAvailable))
	for _, v := range c.UpgradesAvailable {
		up = append(up, types.StringValue(v))
	}
	net := ""
	if c.PrivateNetwork != nil {
		net = strings.ToLower(c.PrivateNetwork.ID)
	}
	set := map[string]attr.Value{
		"id": types.StringValue(cid), "name": types.StringValue(c.Name), "state": types.StringValue(c.State), "version": types.StringValue(c.Version),
		"upgrades_available": types.ListValueMust(types.StringType, up), "node_count": types.Int64Value(c.NodeCount),
		"endpoint": stringOrNull(c.Endpoint), "ca_certificate": stringOrNull(c.APICaPem), "ipv4_address": stringOrNull(c.PublicIPv4),
		"ipv6_address": stringOrNull(c.PublicIPv6), "hostname": stringOrNull(c.Hostname), "network_id": stringOrNull(net),
		"registry_hostname": stringOrNull(c.Registry.InternalName), "registry_public_hostname": stringOrNull(c.Registry.PublicName),
	}
	for k, v := range set {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(k), v)...)
	}
}
