// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/float64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/float64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() { registerResource(NewDatabaseDBResource) }

var (
	_ resource.Resource                = (*databaseDBResource)(nil)
	_ resource.ResourceWithConfigure   = (*databaseDBResource)(nil)
	_ resource.ResourceWithImportState = (*databaseDBResource)(nil)
)

// NewDatabaseDBResource returns the faastic_database_db resource.
func NewDatabaseDBResource() resource.Resource { return &databaseDBResource{} }

type databaseDBResource struct{ pd *providerData }

type databaseDBModel struct {
	ID         types.String  `tfsdk:"id"`
	DatabaseID types.String  `tfsdk:"database_id"`
	Name       types.String  `tfsdk:"name"`
	MaxSizeGb  types.Float64 `tfsdk:"max_size_gb"`
	MaxObjects types.Int64   `tfsdk:"max_objects"`
	SizeBytes  types.Int64   `tfsdk:"size_bytes"`
}

func (r *databaseDBResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_db"
}

func (r *databaseDBResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A database inside a `faastic_database` (PostgreSQL, MySQL), or a bucket of a `faastic_s3_storage`. Free.\n\n" +
			"**Destroy deletes the database and all its data** (S3: the bucket must be empty). Every argument replaces it. " +
			"Ownership and grants come from `faastic_database_user` roles.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "`<database_id>/<name>`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"database_id": schema.StringAttribute{Required: true, MarkdownDescription: "Id of the `faastic_database` or `faastic_s3_storage`.",
				Validators: []validator.String{uuidValidator()}, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"name": schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "Database name: lowercase letters, digits and `_`. S3: bucket name, 3-63 of `a-z 0-9 . -`.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 63), noSurroundingSpace()}},
			"max_size_gb": schema.Float64Attribute{Optional: true, MarkdownDescription: "S3 only: bucket quota in GB.",
				Validators:    []validator.Float64{float64validator.AtLeast(0.001)},
				PlanModifiers: []planmodifier.Float64{float64planmodifier.RequiresReplace()}},
			"max_objects": schema.Int64Attribute{Optional: true, MarkdownDescription: "S3 only: bucket quota in objects.",
				Validators:    []validator.Int64{int64validator.AtLeast(1)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}},
			"size_bytes": schema.Int64Attribute{Computed: true, MarkdownDescription: "Size in bytes, when the engine reports it."},
		},
	}
}

func (r *databaseDBResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *databaseDBResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan databaseDBModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in := client.DataDatabaseInput{Name: plan.Name.ValueString()}
	if !plan.MaxSizeGb.IsNull() {
		v := plan.MaxSizeGb.ValueFloat64()
		in.MaxSizeGb = &v
	}
	if !plan.MaxObjects.IsNull() {
		v := plan.MaxObjects.ValueInt64()
		in.MaxObjects = &v
	}
	dbID := plan.DatabaseID.ValueString()
	unlock := r.pd.locks.Lock("service:" + dbID)
	defer unlock()
	list, err := r.pd.client.CreateDataDatabase(ctx, dbID, in)
	if err != nil {
		addAPIError(&resp.Diagnostics, "create database "+in.Name+" on "+dbID, "faastic_database_db", err)
		return
	}
	plan.ID = types.StringValue(strings.ToLower(dbID) + "/" + in.Name)
	plan.SizeBytes = types.Int64Null()
	for _, d := range list {
		if d.Name == in.Name && d.Bytes != nil {
			plan.SizeBytes = types.Int64Value(*d.Bytes)
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *databaseDBResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st databaseDBModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	list, err := r.pd.client.ListDataDatabases(ctx, st.DatabaseID.ValueString())
	if client.IsNotFound(err) || isDeletedInstance(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read databases of "+st.DatabaseID.ValueString(), "faastic_database_db", err)
		return
	}
	for _, d := range list {
		if d.Name == st.Name.ValueString() {
			st.SizeBytes = types.Int64Null()
			if d.Bytes != nil {
				st.SizeBytes = types.Int64Value(*d.Bytes)
			}
			st.ID = types.StringValue(strings.ToLower(st.DatabaseID.ValueString()) + "/" + d.Name)
			resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

// Update is never called: every argument replaces the database.
func (r *databaseDBResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Update not supported", "A database cannot be changed in place. This is a bug in the provider.")
}

func (r *databaseDBResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st databaseDBModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	dbID := st.DatabaseID.ValueString()
	unlock := r.pd.locks.Lock("service:" + dbID)
	defer unlock()
	err := r.pd.client.DeleteDataDatabase(ctx, dbID, st.Name.ValueString())
	if err != nil && !client.IsNotFound(err) && !isDeletedInstance(err) {
		addAPIError(&resp.Diagnostics, "delete database "+st.Name.ValueString(), "faastic_database_db", err)
	}
}

func (r *databaseDBResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, name, err := parseServiceAndName(req.ID)
	if err != nil {
		addImportIDError(&resp.Diagnostics, "faastic_database_db", req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id+"/"+name)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("database_id"), id)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
}
