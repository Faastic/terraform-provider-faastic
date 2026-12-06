// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() {
	registerDataSource(NewServicesDataSource)
	registerDataSource(NewServiceDataSource)
}

var serviceAttrTypes = map[string]attr.Type{
	"id": types.StringType, "type": types.StringType, "status": types.StringType, "label": types.StringType, "name": types.StringType,
	"product_id": types.StringType, "product_name": types.StringType, "project_id": types.StringType,
	"ending_at": types.StringType, "paid_through": types.StringType, "delete_protection": types.BoolType,
	"labels": types.MapType{ElemType: types.StringType},
}

// serviceAttributes are the computed attributes of one service.
func serviceAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"type":              schema.StringAttribute{Computed: true, MarkdownDescription: "Service type, e.g. `vps`, `domain`, `hosting`, `database`, `object_storage`, `load_balancer`."},
		"status":            schema.StringAttribute{Computed: true, MarkdownDescription: "Status, e.g. `pending`, `active`, `suspended`, `terminated`."},
		"label":             schema.StringAttribute{Computed: true, MarkdownDescription: "What the portal shows: plan and name."},
		"name":              schema.StringAttribute{Computed: true, MarkdownDescription: "The service's own name: server name, domain or hosting domain."},
		"product_id":        schema.StringAttribute{Computed: true, MarkdownDescription: "Product UUID."},
		"product_name":      schema.StringAttribute{Computed: true, MarkdownDescription: "Product name."},
		"project_id":        schema.StringAttribute{Computed: true, MarkdownDescription: "Project UUID."},
		"ending_at":         schema.StringAttribute{Computed: true, MarkdownDescription: "When a scheduled cancellation ends the service (RFC 3339); null when none."},
		"paid_through":      schema.StringAttribute{Computed: true, MarkdownDescription: "End of the last paid period (RFC 3339)."},
		"delete_protection": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether delete protection is on."},
		"labels":            schema.MapAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Key/value labels."},
	}
}

func serviceValues(s client.Service) map[string]attr.Value {
	return map[string]attr.Value{
		"id": types.StringValue(s.ID), "type": types.StringValue(s.Type), "status": types.StringValue(s.Status),
		"label": stringOrNull(s.Label), "name": stringOrNull(firstNonEmpty(s.Name, s.Label)), "product_id": stringOrNull(s.ProductID), "product_name": stringOrNull(s.ProductName),
		"project_id": stringOrNull(s.Project.ID), "ending_at": stringOrNull(s.EndingAt),
		"paid_through": stringOrNull(s.PaidThrough), "delete_protection": types.BoolValue(s.Protection.Delete),
		"labels": stringMapValue(s.Labels),
	}
}

// ---------------------------------------------------------------- faastic_services

// NewServicesDataSource returns the faastic_services data source.
func NewServicesDataSource() datasource.DataSource { return &servicesDataSource{} }

type servicesDataSource struct{ pd *providerData }

type servicesModel struct {
	Type      types.String `tfsdk:"type"`
	ProjectID types.String `tfsdk:"project_id"`
	Labels    types.Map    `tfsdk:"labels"`
	Services  types.List   `tfsdk:"services"`
}

func (d *servicesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_services"
}

func (d *servicesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	nested := serviceAttributes()
	nested["id"] = schema.StringAttribute{Computed: true, MarkdownDescription: "Service UUID."}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organization's services that are not terminated, optionally filtered. Every " +
			"filter that is set must match.",
		Attributes: map[string]schema.Attribute{
			"type":       schema.StringAttribute{Optional: true, MarkdownDescription: "Only services of this type, e.g. `vps`."},
			"project_id": schema.StringAttribute{Optional: true, MarkdownDescription: "Only services in this project.", Validators: []validator.String{uuidValidator()}},
			"labels": schema.MapAttribute{
				Optional: true, ElementType: types.StringType,
				MarkdownDescription: "Only services that carry all of these labels with these values.",
			},
			"services": schema.ListNestedAttribute{
				Computed: true, MarkdownDescription: "The matching services.",
				NestedObject: schema.NestedAttributeObject{Attributes: nested},
			},
		},
	}
}

func (d *servicesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *servicesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg servicesModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	labels, diags := stringsFromMap(ctx, cfg.Labels)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	all, err := d.pd.client.ListServices(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list services", "", err)
		return
	}
	elems := []attr.Value{}
	for _, s := range all {
		if !cfg.Type.IsNull() && s.Type != cfg.Type.ValueString() {
			continue
		}
		if !cfg.ProjectID.IsNull() && !eqID(s.Project.ID, cfg.ProjectID.ValueString()) {
			continue
		}
		match := true
		for k, v := range labels {
			if s.Labels[k] != v {
				match = false
			}
		}
		if !match {
			continue
		}
		elems = append(elems, types.ObjectValueMust(serviceAttrTypes, serviceValues(s)))
	}
	cfg.Services = types.ListValueMust(types.ObjectType{AttrTypes: serviceAttrTypes}, elems)
	resp.Diagnostics.Append(resp.State.Set(ctx, cfg)...)
}

// ---------------------------------------------------------------- faastic_service

// NewServiceDataSource returns the faastic_service data source.
func NewServiceDataSource() datasource.DataSource { return &serviceDataSource{} }

type serviceDataSource struct{ pd *providerData }

func (d *serviceDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service"
}

func (d *serviceDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := serviceAttributes()
	attrs["id"] = schema.StringAttribute{Required: true, MarkdownDescription: "Service UUID.", Validators: []validator.String{uuidValidator()}}
	resp.Schema = schema.Schema{
		MarkdownDescription: "One service of any type, by id. Use `faastic_services` to find one by type, project or labels.",
		Attributes:          attrs,
	}
}

func (d *serviceDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *serviceDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := d.pd.client.GetService(ctx, id.ValueString())
	if err != nil {
		addAPIError(&resp.Diagnostics, "read service "+id.ValueString(), "", err)
		return
	}
	for k, v := range serviceValues(*s) {
		if k == "id" {
			continue
		}
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(k), v)...)
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
