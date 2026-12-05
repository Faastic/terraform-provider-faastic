// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() {
	registerDataSource(func() datasource.DataSource { return &loadBalancerDataSource{} })
}

type loadBalancerDataSource struct{ lookupDS }

var lbListenerAttrTypes = map[string]attr.Type{
	"id": types.StringType, "protocol": types.StringType, "listen_port": types.Int64Type,
	"destination_port": types.Int64Type, "certificate_ids": types.ListType{ElemType: types.StringType},
	"managed_by": types.StringType,
}

var lbTargetAttrTypes = map[string]attr.Type{
	"id": types.StringType, "server_id": types.StringType, "ip": types.StringType, "address": types.StringType,
	"label": types.StringType, "weight": types.Int64Type, "enabled": types.BoolType, "health": types.StringType,
}

var lbLimitsAttrTypes = map[string]attr.Type{
	"max_listeners": types.Int64Type, "max_targets": types.Int64Type, "max_certificates": types.Int64Type,
	"max_connections": types.Int64Type,
}

func (d *loadBalancerDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_load_balancer"
}

func (d *loadBalancerDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	a := idNameAttrs("Load balancer (service)")
	a["name"] = schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Exact label of the load balancer service."}
	c := func(t string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: t}
	}
	a["status"] = c("Service status, e.g. `active`.")
	a["product"] = c("Plan name.")
	a["ipv4_address"] = c("Public IPv4 address.")
	a["algorithm"] = c("`round_robin`, `least_connections` or `source_ip`.")
	a["in_sync"] = schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the latest configuration is live on the load balancer."}
	a["apply_error"] = c("Why the latest configuration could not be applied, if it could not.")
	a["listeners"] = schema.ListNestedAttribute{
		Computed: true, MarkdownDescription: "Listeners by port, including those created by Kubernetes (`managed_by` set; never managed by Terraform).",
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"id": c("Listener UUID."), "protocol": c("`http`, `https` or `tcp`."),
			"listen_port":      schema.Int64Attribute{Computed: true, MarkdownDescription: "Port the load balancer listens on."},
			"destination_port": schema.Int64Attribute{Computed: true, MarkdownDescription: "Port on the targets."},
			"certificate_ids":  schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Certificates served (https)."},
			"managed_by":       c("Set when Kubernetes owns the listener, e.g. `k8s:default/web/443`."),
		}},
	}
	a["targets"] = schema.ListNestedAttribute{
		Computed: true, MarkdownDescription: "Targets with their current health.",
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"id": c("Target UUID."), "server_id": c("Server service UUID, for a server target."),
			"ip": c("IP address, for an IP target."), "address": c("Address traffic goes to."), "label": c("Display name."),
			"weight":  schema.Int64Attribute{Computed: true, MarkdownDescription: "Share of traffic."},
			"enabled": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether it receives traffic."},
			"health":  c("`UP`, `DOWN` or another state the load balancer reports; empty when unknown."),
		}},
	}
	a["limits"] = schema.SingleNestedAttribute{
		Computed: true, MarkdownDescription: "The plan's limits.",
		Attributes: map[string]schema.Attribute{
			"max_listeners":    schema.Int64Attribute{Computed: true, MarkdownDescription: "Listeners."},
			"max_targets":      schema.Int64Attribute{Computed: true, MarkdownDescription: "Targets."},
			"max_certificates": schema.Int64Attribute{Computed: true, MarkdownDescription: "Certificates per listener."},
			"max_connections":  schema.Int64Attribute{Computed: true, MarkdownDescription: "Concurrent connections."},
		},
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An existing load balancer, by `id` or `name` (its service label), with its listeners, targets and sync state.",
		Attributes:          a,
	}
}

func (d *loadBalancerDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	id, name := readIDName(ctx, req, resp)
	if resp.Diagnostics.HasError() {
		return
	}
	all, err := d.pd.client.ListLoadBalancers(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list load balancers", "", err)
		return
	}
	var hits []client.LoadBalancerSummary
	for _, l := range all {
		if matchesIDName(id, name, l.ServiceID, l.Label) {
			hits = append(hits, l)
		}
	}
	if !oneMatch(&resp.Diagnostics, "load balancer", id.ValueString()+name.ValueString(), len(hits)) {
		return
	}
	sum := hits[0]
	lb, err := d.pd.client.GetLoadBalancer(ctx, sum.ServiceID)
	if err != nil {
		addAPIError(&resp.Diagnostics, "read load balancer "+sum.ServiceID, "", err)
		return
	}
	listeners := make([]attr.Value, 0, len(lb.Services))
	for _, s := range lb.Services {
		certs := make([]string, 0, len(s.CertificateIDs))
		for _, c := range s.CertificateIDs {
			certs = append(certs, strings.ToLower(c))
		}
		listeners = append(listeners, types.ObjectValueMust(lbListenerAttrTypes, map[string]attr.Value{
			"id": types.StringValue(strings.ToLower(s.ID)), "protocol": types.StringValue(s.Protocol),
			"listen_port": types.Int64Value(s.ListenPort), "destination_port": types.Int64Value(s.DestinationPort),
			"certificate_ids": stringListValue(certs), "managed_by": stringOrNull(s.ManagedBy),
		}))
	}
	targets := make([]attr.Value, 0, len(lb.Targets))
	for _, t := range lb.Targets {
		srv, ip := types.StringNull(), types.StringNull()
		if t.Kind == "server" {
			srv = types.StringValue(strings.ToLower(t.TargetServiceID))
		} else {
			ip = types.StringValue(t.Address)
		}
		targets = append(targets, types.ObjectValueMust(lbTargetAttrTypes, map[string]attr.Value{
			"id": types.StringValue(strings.ToLower(t.ID)), "server_id": srv, "ip": ip,
			"address": stringOrNull(t.ResolvedAddress), "label": stringOrNull(t.Label),
			"weight": types.Int64Value(t.Weight), "enabled": types.BoolValue(t.Enabled), "health": stringOrNull(t.Health),
		}))
	}
	for k, v := range map[string]attr.Value{
		"id": types.StringValue(strings.ToLower(sum.ServiceID)), "name": types.StringValue(sum.Label),
		"status": types.StringValue(sum.Status), "product": stringOrNull(sum.Product),
		"ipv4_address": stringOrNull(lb.IPv4), "algorithm": types.StringValue(lb.Algorithm),
		"in_sync": types.BoolValue(lb.InSync), "apply_error": stringOrNull(lb.ApplyError),
		"listeners": types.ListValueMust(types.ObjectType{AttrTypes: lbListenerAttrTypes}, listeners),
		"targets":   types.ListValueMust(types.ObjectType{AttrTypes: lbTargetAttrTypes}, targets),
		"limits": types.ObjectValueMust(lbLimitsAttrTypes, map[string]attr.Value{
			"max_listeners": types.Int64Value(lb.Limits.MaxServices), "max_targets": types.Int64Value(lb.Limits.MaxTargets),
			"max_certificates": types.Int64Value(lb.Limits.MaxCertificates), "max_connections": types.Int64Value(lb.Limits.MaxConnections),
		}),
	} {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(k), v)...)
	}
}
