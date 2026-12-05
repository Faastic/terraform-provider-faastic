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
	registerDataSource(func() datasource.DataSource { return &databaseAdminCredentialsDataSource{} })
	registerDataSource(func() datasource.DataSource { return &databaseConnectionDataSource{} })
}

// faastic_database_admin_credentials

type databaseAdminCredentialsDataSource struct{ lookupDS }

func (d *databaseAdminCredentialsDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return nil
}

func (d *databaseAdminCredentialsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_admin_credentials"
}

func (d *databaseAdminCredentialsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The admin user and password of a `faastic_database` (S3: the admin access key and secret). " +
			"**The password ends up in the Terraform state** (marked sensitive): read it only when you need it, and prefer " +
			"`faastic_database_user` with a narrower role for applications. Needs the owner or admin role.",
		Attributes: map[string]schema.Attribute{
			"database_id": schema.StringAttribute{Required: true, MarkdownDescription: "Id of the `faastic_database` or `faastic_s3_storage`.",
				Validators: []validator.String{uuidValidator()}},
			"username": schema.StringAttribute{Computed: true, MarkdownDescription: "Admin user (S3: access key id)."},
			"password": schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Admin password (S3: secret key)."},
		},
	}
}

func (d *databaseAdminCredentialsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("database_id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	c, err := d.pd.client.GetDataAdminCredentials(ctx, id.ValueString())
	if err != nil {
		addAPIError(&resp.Diagnostics, "read the admin credentials of "+id.ValueString(), "faastic_database", err)
		return
	}
	for k, v := range map[string]types.String{"database_id": id, "username": types.StringValue(c.User), "password": types.StringValue(c.Secret)} {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(k), v)...)
	}
}

// faastic_database_connection

type databaseConnectionDataSource struct{ lookupDS }

var connLineType = types.ObjectType{AttrTypes: map[string]attr.Type{"label": types.StringType, "value": types.StringType}}

var connEndpointType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"host": types.StringType, "port": types.Int64Type, "lines": types.ListType{ElemType: connLineType}, "notes": types.ListType{ElemType: types.StringType},
}}

func (d *databaseConnectionDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return nil
}

func (d *databaseConnectionDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_connection"
}

func (d *databaseConnectionDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	endpoint := func(which string) schema.SingleNestedAttribute {
		return schema.SingleNestedAttribute{
			Computed: true, MarkdownDescription: "The " + which + " endpoint; null when there is none.",
			Attributes: map[string]schema.Attribute{
				"host": schema.StringAttribute{Computed: true, MarkdownDescription: "Host name or address."},
				"port": schema.Int64Attribute{Computed: true, MarkdownDescription: "Port."},
				"lines": schema.ListNestedAttribute{
					Computed: true, MarkdownDescription: "Ready-made connection URIs and commands. `PASSWORD` is a placeholder.",
					NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
						"label": schema.StringAttribute{Computed: true, MarkdownDescription: "What it is, e.g. `URI`."},
						"value": schema.StringAttribute{Computed: true, MarkdownDescription: "The URI or command."},
					}},
				},
				"notes": schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Hints, e.g. about TLS."},
			},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "How to connect to a `faastic_database` or `faastic_s3_storage`: host, port and ready-made URIs " +
			"(with `PASSWORD` as a placeholder, so nothing secret is stored), and the CA bundle.",
		Attributes: map[string]schema.Attribute{
			"database_id": schema.StringAttribute{Required: true, MarkdownDescription: "Id of the `faastic_database` or `faastic_s3_storage`.",
				Validators: []validator.String{uuidValidator()}},
			"private":        endpoint("private (network)"),
			"public":         endpoint("public"),
			"ca_certificate": schema.StringAttribute{Computed: true, MarkdownDescription: "PEM CA bundle to verify the TLS certificate."},
		},
	}
}

func endpointValue(c *client.DataConnectionInfo) types.Object {
	if c == nil {
		return types.ObjectNull(connEndpointType.AttrTypes)
	}
	lines := make([]attr.Value, 0, len(c.Lines))
	for _, l := range c.Lines {
		if l.Secret {
			continue
		}
		lines = append(lines, types.ObjectValueMust(connLineType.AttrTypes, map[string]attr.Value{
			"label": types.StringValue(l.Label), "value": types.StringValue(l.Value),
		}))
	}
	notes := make([]attr.Value, 0, len(c.Notes))
	for _, n := range c.Notes {
		notes = append(notes, types.StringValue(n))
	}
	return types.ObjectValueMust(connEndpointType.AttrTypes, map[string]attr.Value{
		"host": types.StringValue(c.Host), "port": types.Int64Value(c.Port),
		"lines": types.ListValueMust(connLineType, lines), "notes": types.ListValueMust(types.StringType, notes),
	})
}

func (d *databaseConnectionDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("database_id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	c, err := d.pd.client.GetDataConnection(ctx, id.ValueString())
	if err != nil {
		addAPIError(&resp.Diagnostics, "read the connection details of "+id.ValueString(), "faastic_database", err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("database_id"), id)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("private"), endpointValue(c.Private))...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("public"), endpointValue(c.Public))...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("ca_certificate"), stringOrNull(c.CAPem))...)
}
