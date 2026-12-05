// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func init() {
	registerDataSource(func() datasource.DataSource { return &serverCredentialsDataSource{} })
}

type serverCredentialsDataSource struct{ lookupDS }

func (d *serverCredentialsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_credentials"
}

func (d *serverCredentialsDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return nil
}

func (d *serverCredentialsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The initial login of a server. **The password ends up in the Terraform state** (marked " +
			"sensitive): read it only when you need it, and prefer SSH keys (`faastic_server.ssh_keys`). The initial " +
			"password stops working once it is changed on the server.",
		Attributes: map[string]schema.Attribute{
			"server_id": schema.StringAttribute{Required: true, MarkdownDescription: "Service UUID of the server.", Validators: []validator.String{uuidValidator()}},
			"username":  schema.StringAttribute{Computed: true, MarkdownDescription: "Login user."},
			"password":  schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Initial password."},
			"note":      schema.StringAttribute{Computed: true, MarkdownDescription: "Where the password works (console, SSH)."},
		},
	}
}

func (d *serverCredentialsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("server_id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	c, err := d.pd.client.GetServerCredentials(ctx, id.ValueString())
	if err != nil {
		addAPIError(&resp.Diagnostics, "read the credentials of server "+id.ValueString(), "faastic_server", err)
		return
	}
	for k, v := range map[string]types.String{
		"server_id": id, "username": types.StringValue(c.Username), "password": types.StringValue(c.Password), "note": stringOrNull(c.Note),
	} {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(k), v)...)
	}
}
