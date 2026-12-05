// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() {
	registerDataSource(NewProjectsDataSource)
	registerDataSource(NewProjectDataSource)
}

var projectAttrTypes = map[string]attr.Type{
	"id": types.StringType, "name": types.StringType, "slug": types.StringType, "is_default": types.BoolType,
}

func projectObject(p client.Project) attr.Value {
	return types.ObjectValueMust(projectAttrTypes, map[string]attr.Value{
		"id": types.StringValue(p.ID), "name": types.StringValue(p.Name),
		"slug": types.StringValue(p.Slug), "is_default": types.BoolValue(p.IsDefault),
	})
}

// ---------------------------------------------------------------- faastic_projects

// NewProjectsDataSource returns the faastic_projects data source.
func NewProjectsDataSource() datasource.DataSource { return &projectsDataSource{} }

type projectsDataSource struct{ pd *providerData }

func (d *projectsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_projects"
}

func (d *projectsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "All projects of the organization the token may see.",
		Attributes: map[string]schema.Attribute{
			"projects": schema.ListNestedAttribute{
				Computed: true, MarkdownDescription: "The projects, in the API's order.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":         schema.StringAttribute{Computed: true, MarkdownDescription: "Project UUID."},
					"name":       schema.StringAttribute{Computed: true, MarkdownDescription: "Name."},
					"slug":       schema.StringAttribute{Computed: true, MarkdownDescription: "URL slug."},
					"is_default": schema.BoolAttribute{Computed: true, MarkdownDescription: "The organization's default project."},
				}},
			},
		},
	}
}

func (d *projectsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *projectsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	ps, err := d.pd.client.ListProjects(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list projects", "", err)
		return
	}
	elems := make([]attr.Value, len(ps))
	for i, p := range ps {
		elems[i] = projectObject(p)
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("projects"),
		types.ListValueMust(types.ObjectType{AttrTypes: projectAttrTypes}, elems))...)
}

// ---------------------------------------------------------------- faastic_project

// NewProjectDataSource returns the faastic_project data source.
func NewProjectDataSource() datasource.DataSource { return &projectDataSource{} }

type projectDataSource struct{ pd *providerData }

type projectDataModel struct {
	ID        types.String `tfsdk:"id"`
	Name      types.String `tfsdk:"name"`
	Default   types.Bool   `tfsdk:"default"`
	Slug      types.String `tfsdk:"slug"`
	IsDefault types.Bool   `tfsdk:"is_default"`
}

func (d *projectDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project"
}

func (d *projectDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One project, by `id`, by exact `name`, or the organization's default project with " +
			"`default = true`. Set exactly one of the three.",
		Attributes: map[string]schema.Attribute{
			"id":         schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Project UUID.", Validators: []validator.String{uuidValidator()}},
			"name":       schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Exact name. Fails when several projects have it."},
			"default":    schema.BoolAttribute{Optional: true, MarkdownDescription: "Select the organization's default project."},
			"slug":       schema.StringAttribute{Computed: true, MarkdownDescription: "URL slug."},
			"is_default": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether it is the default project."},
		},
	}
}

func (d *projectDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{datasourcevalidator.ExactlyOneOf(
		path.MatchRoot("id"), path.MatchRoot("name"), path.MatchRoot("default"))}
}

func (d *projectDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *projectDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg projectDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var found *client.Project
	switch {
	case !cfg.ID.IsNull():
		p, err := d.pd.client.GetProject(ctx, cfg.ID.ValueString())
		if err != nil {
			addAPIError(&resp.Diagnostics, "read project "+cfg.ID.ValueString(), "", err)
			return
		}
		found = p
	default:
		ps, err := d.pd.client.ListProjects(ctx)
		if err != nil {
			addAPIError(&resp.Diagnostics, "list projects", "", err)
			return
		}
		var hits []client.Project
		for _, p := range ps {
			if (!cfg.Name.IsNull() && p.Name == cfg.Name.ValueString()) || (cfg.Default.ValueBool() && p.IsDefault) {
				hits = append(hits, p)
			}
		}
		what := fmt.Sprintf("named %q", cfg.Name.ValueString())
		if cfg.Default.ValueBool() {
			what = "that is the default"
		} else if !cfg.Default.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("default"), "Invalid default", "Set default = true, or use id or name.")
			return
		}
		if !oneMatch(&resp.Diagnostics, "project", what, len(hits)) {
			return
		}
		found = &hits[0]
	}
	cfg.ID, cfg.Name = types.StringValue(found.ID), types.StringValue(found.Name)
	cfg.Slug, cfg.IsDefault = types.StringValue(found.Slug), types.BoolValue(found.IsDefault)
	resp.Diagnostics.Append(resp.State.Set(ctx, cfg)...)
}

// oneMatch adds an error unless n is exactly 1.
func oneMatch(diags interface {
	AddError(string, string)
}, kind, what string, n int) bool {
	switch n {
	case 1:
		return true
	case 0:
		diags.AddError("No "+kind+" found", fmt.Sprintf("No %s %s is visible to the API token.", kind, what))
	default:
		diags.AddError("Several "+kind+"s found", fmt.Sprintf("%d %ss %s exist; select by id instead.", n, kind, what))
	}
	return false
}

// eqID compares UUIDs case-insensitively.
func eqID(a, b string) bool { return strings.EqualFold(a, b) }
