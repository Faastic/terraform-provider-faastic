// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() { registerResource(NewDatabaseResource) }

var (
	_ resource.Resource                = (*databaseResource)(nil)
	_ resource.ResourceWithConfigure   = (*databaseResource)(nil)
	_ resource.ResourceWithImportState = (*databaseResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*databaseResource)(nil)
)

var databaseKind = billableKind{
	noun: "managed database", resourceType: "faastic_database", productType: "database",
	serviceTypes: []string{"database"}, example: "pg-s1",
	renamable: true, planChangeable: true,
}

// NewDatabaseResource returns the faastic_database resource.
func NewDatabaseResource() resource.Resource { return &databaseResource{} }

type databaseResource struct{ pd *providerData }

type databaseModel struct {
	billableBase
	dataAccess
	Engine              types.String `tfsdk:"engine"`
	Version             types.String `tfsdk:"version"`
	Mode                types.String `tfsdk:"mode"`
	NetworkID           types.String `tfsdk:"network_id"`
	RestoreFromBackupID types.String `tfsdk:"restore_from_backup_id"`
	MaintenanceDay      types.Int64  `tfsdk:"maintenance_day"`
	MaintenanceHour     types.Int64  `tfsdk:"maintenance_hour"`
	BackupHour          types.Int64  `tfsdk:"backup_hour"`
	BackupKeepDaily     types.Int64  `tfsdk:"backup_keep_daily"`
	Parameters          types.Map    `tfsdk:"parameters"`
	StorageGB           types.Int64  `tfsdk:"storage_gb"`
	EngineVersion       types.String `tfsdk:"engine_version"`
	State               types.String `tfsdk:"state"`
	Host                types.String `tfsdk:"host"`
	Port                types.Int64  `tfsdk:"port"`
	PrivateAddress      types.String `tfsdk:"private_address"`
	PublicAddress       types.String `tfsdk:"public_address"`
	AdminUser           types.String `tfsdk:"admin_user"`
	CACertificate       types.String `tfsdk:"ca_certificate"`
	InSync              types.Bool   `tfsdk:"in_sync"`
	ApplyError          types.String `tfsdk:"apply_error"`
}

func (r *databaseResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database"
}

func (r *databaseResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keepS := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	keepI := []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}
	a := billableAttributes(databaseKind)
	dataAccessAttributes(a, "database")
	optInt := func(desc string, lo, hi int64) schema.Int64Attribute {
		return schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: desc + " Unset: not managed.",
			Validators: []validator.Int64{int64validator.Between(lo, hi)}, PlanModifiers: keepI}
	}
	computed := func(d string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: d}
	}
	a["engine"] = schema.StringAttribute{Computed: true, PlanModifiers: keepS,
		MarkdownDescription: "`postgres`, `mysql` or `valkey`: set by the product."}
	a["version"] = schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), replaceUnlessImported()},
		MarkdownDescription: "Engine major version, e.g. `18`. Default: the newest offered. Changing it replaces the database (no in-place upgrade yet)."}
	a["mode"] = schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), replaceUnlessImported()},
		Validators:          []validator.String{stringvalidator.OneOf("cache", "durable")},
		MarkdownDescription: "Valkey only: `cache` (no persistence) or `durable` (default). Changing it replaces the database."}
	a["restore_from_backup_id"] = schema.StringAttribute{Optional: true, Validators: []validator.String{uuidValidator()},
		PlanModifiers:       []planmodifier.String{replaceUnlessImported()},
		MarkdownDescription: "Create only: load this backup (of one of your instances, same engine) into the new database. The source stays untouched. Changing it replaces the database."}
	a["maintenance_day"] = optInt("Day of the weekly 60-minute maintenance window, 0 = Sunday … 6 = Saturday.", 0, 6)
	a["maintenance_hour"] = optInt("Start hour of the maintenance window, 0-23, Brussels time.", 0, 23)
	a["backup_hour"] = optInt("Hour of the daily backup, 0-23, Brussels time.", 0, 23)
	a["backup_keep_daily"] = optInt("How many daily backups are kept, 1-35.", 1, 35)
	a["parameters"] = schema.MapAttribute{Optional: true, Computed: true, ElementType: types.StringType,
		PlanModifiers: []planmodifier.Map{mapplanmodifier.UseStateForUnknown()},
		MarkdownDescription: "Allow-listed engine parameters, e.g. `{ work_mem = \"64\", max_connections = \"200\" }`. Values are " +
			"strings; numbers and `true`/`false` are sent as such. Removing a key resets it to the plan default. Some parameters " +
			"restart the engine. Unset: not managed."}
	a["storage_gb"] = schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepI,
		MarkdownDescription: "Disk size in GB: the plan's disk plus extra storage. Can only grow, in the unit the plan sells it in " +
			"(see the portal); the disk grows online. Unset: not managed."}
	a["engine_version"] = computed("Exact running version, e.g. `18.1`.")
	a["state"] = computed("Instance state, e.g. `available`, `modifying`, `backing_up`.")
	a["host"] = schema.StringAttribute{Computed: true, PlanModifiers: keepS, MarkdownDescription: "Host name or address to connect to (private first)."}
	a["port"] = schema.Int64Attribute{Computed: true, PlanModifiers: keepI, MarkdownDescription: "The engine's port."}
	a["private_address"] = computed("Address on `network_id`.")
	a["public_address"] = computed("Public address, when `public_access` is on.")
	a["admin_user"] = computed("Name of the admin user (its password: data source `faastic_database_admin_credentials`).")
	a["ca_certificate"] = computed("PEM CA bundle to verify the database's TLS certificate.")
	a["in_sync"] = schema.BoolAttribute{Computed: true, MarkdownDescription: "The configuration has reached the instance."}
	a["apply_error"] = computed("Why the last configuration push failed, if it did.")
	resp.Schema = schema.Schema{
		MarkdownDescription: billableDescription(databaseKind, "A managed PostgreSQL, MySQL or Valkey instance. The engine comes with the product.") +
			"\n\nUsers and databases: `faastic_database_user`, `faastic_database_db`. Backups and restores in place are actions, " +
			"not settings: use the portal or the API.",
		Attributes: a,
	}
}

func (r *databaseResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *databaseResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	var st, plan *databaseModel
	if !req.State.Raw.IsNull() {
		st = &databaseModel{}
		resp.Diagnostics.Append(req.State.Get(ctx, st)...)
	}
	if !req.Plan.Raw.IsNull() {
		plan = &databaseModel{}
		resp.Diagnostics.Append(req.Plan.Get(ctx, plan)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	var sb, pb *billableBase
	if st != nil {
		sb = &st.billableBase
	}
	if plan != nil {
		pb = &plan.billableBase
	}
	if pid := billablePlan(ctx, r.pd, &resp.Diagnostics, databaseKind, sb, pb, len(resp.RequiresReplace) > 0); pid != "" {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("product_id"), pid)...)
	}
	if st != nil && plan != nil && !plan.StorageGB.IsUnknown() && !plan.StorageGB.IsNull() && !st.StorageGB.IsNull() &&
		plan.StorageGB.ValueInt64() < st.StorageGB.ValueInt64() {
		resp.Diagnostics.AddAttributeError(path.Root("storage_gb"), "Storage cannot shrink",
			fmt.Sprintf("The disk is %d GB; storage can only grow.", st.StorageGB.ValueInt64()))
	}
}

func (r *databaseResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan databaseModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()
	id := orderBillable(ctx, r.pd, &resp.Diagnostics, databaseKind, &plan.billableBase, func(in *client.OrderInput) {
		in.Version, in.Mode = plan.Version.ValueString(), plan.Mode.ValueString()
		in.NetworkID, in.RestoreFromBackupID = plan.NetworkID.ValueString(), plan.RestoreFromBackupID.ValueString()
	})
	if id == "" {
		return
	}
	// From here on the database exists: an error leaves it in the state
	// (tainted), never orders it a second time.
	fail := func() {
		m := plan
		m.nullUnknowns()
		resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
	}
	if err := waitProvisioned(ctx, r.pd, id); err != nil {
		addAPIError(&resp.Diagnostics, "wait for database "+plan.Name.ValueString(), databaseKind.resourceType, err)
		fail()
		return
	}
	if err := waitDataReady(ctx, r.pd, id); err != nil {
		addAPIError(&resp.Diagnostics, "wait for database "+plan.Name.ValueString(), databaseKind.resourceType, err)
		fail()
		return
	}
	if r.apply(ctx, &resp.Diagnostics, id, nil, &plan); resp.Diagnostics.HasError() {
		fail()
		return
	}
	if r.read(ctx, &resp.Diagnostics, &plan); resp.Diagnostics.HasError() {
		fail()
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (m *databaseModel) nullUnknowns() {
	m.billableBase.nullUnknowns()
	m.dataAccess.nullUnknowns()
	for _, v := range []*types.String{&m.Engine, &m.Version, &m.Mode, &m.NetworkID, &m.EngineVersion, &m.State, &m.Host,
		&m.PrivateAddress, &m.PublicAddress, &m.AdminUser, &m.CACertificate, &m.ApplyError} {
		if v.IsUnknown() {
			*v = types.StringNull()
		}
	}
	for _, v := range []*types.Int64{&m.MaintenanceDay, &m.MaintenanceHour, &m.BackupHour, &m.BackupKeepDaily, &m.StorageGB, &m.Port} {
		if v.IsUnknown() {
			*v = types.Int64Null()
		}
	}
	if m.InSync.IsUnknown() {
		m.InSync = types.BoolNull()
	}
	if m.Parameters.IsUnknown() {
		m.Parameters = types.MapNull(types.StringType)
	}
}

// apply brings the settings to the plan; st is nil right after create.
func (r *databaseResource) apply(ctx context.Context, diags *diag.Diagnostics, id string, st, plan *databaseModel) {
	rt := databaseKind.resourceType
	var sb *billableBase
	var sa *dataAccess
	if st != nil {
		sb, sa = &st.billableBase, &st.dataAccess
	}
	applyBillableSettings(ctx, r.pd, diags, databaseKind, id, sb, &plan.billableBase)
	if diags.HasError() {
		return
	}
	cur, err := r.pd.client.GetDataInstance(ctx, id)
	if err != nil {
		addAPIError(diags, "read database "+id, rt, err)
		return
	}
	applyDataAccess(ctx, r.pd, diags, rt, id, sa, plan.dataAccess, cur)
	if diags.HasError() {
		return
	}
	set := func(v types.Int64, cur int64) (int64, bool) {
		if v.IsNull() || v.IsUnknown() || v.ValueInt64() == cur {
			return cur, false
		}
		return v.ValueInt64(), true
	}
	day, c1 := set(plan.MaintenanceDay, cur.Maintenance.DayOfWeek)
	hour, c2 := set(plan.MaintenanceHour, cur.Maintenance.Hour)
	if c1 || c2 {
		if _, err := r.pd.client.SetDataMaintenance(ctx, id, client.DataMaintenance{DayOfWeek: day, Hour: hour}); err != nil {
			addAPIError(diags, "set the maintenance window of database "+id, rt, err)
			return
		}
	}
	bh, c3 := set(plan.BackupHour, cur.BackupSettings.Hour)
	keep, c4 := set(plan.BackupKeepDaily, cur.BackupSettings.KeepDaily)
	if c3 || c4 {
		if _, err := r.pd.client.SetDataBackupSettings(ctx, id, client.DataBackupSettings{Hour: bh, KeepDaily: keep}); err != nil {
			addAPIError(diags, "set the backup schedule of database "+id, rt, err)
			return
		}
	}
	if !plan.Parameters.IsNull() && !plan.Parameters.IsUnknown() {
		want, d := stringsFromMap(ctx, plan.Parameters)
		diags.Append(d...)
		patch := map[string]any{}
		for k, v := range want {
			if old, ok := cur.Parameters[k]; !ok || paramString(old) != v {
				patch[k] = paramValue(v)
			}
		}
		for k := range cur.Parameters {
			if _, ok := want[k]; !ok {
				patch[k] = nil // back to the plan default
			}
		}
		if len(patch) > 0 {
			if _, err := r.pd.client.SetDataParameters(ctx, id, patch); err != nil {
				addAPIError(diags, "set parameters of database "+id, rt, err)
				return
			}
		}
	}
	if !plan.StorageGB.IsNull() && !plan.StorageGB.IsUnknown() && plan.StorageGB.ValueInt64() > cur.Plan.DiskGb {
		growDataStorage(ctx, r.pd, diags, rt, id, plan.StorageGB.ValueInt64())
	}
}

// growDataStorage adds whole units of extra storage to reach wantGB.
func growDataStorage(ctx context.Context, pd *providerData, diags *diag.Diagnostics, rt, id string, wantGB int64) {
	info, err := pd.client.GetDataStorage(ctx, id)
	if err != nil {
		addAPIError(diags, "read the storage of "+id, rt, err)
		return
	}
	if info.UnitGb == nil || *info.UnitGb <= 0 {
		diags.AddAttributeError(path.Root("storage_gb"), "Extra storage not offered", "Extra storage isn't offered for this plan yet.")
		return
	}
	add := wantGB - info.TotalGb
	if add%*info.UnitGb != 0 {
		diags.AddAttributeError(path.Root("storage_gb"), "Storage comes in units",
			fmt.Sprintf("Storage is added in units of %d GB on top of %d GB: pick %d or %d.", *info.UnitGb, info.TotalGb,
				info.TotalGb+(add / *info.UnitGb)**info.UnitGb, info.TotalGb+(add / *info.UnitGb + 1)**info.UnitGb))
		return
	}
	if _, err := pd.client.AddDataStorage(ctx, id, add / *info.UnitGb); err != nil {
		addAPIError(diags, "add storage to "+id, rt, err)
	}
}

// read fills m from the API; it reports gone by setting m.ID to null.
func (r *databaseResource) read(ctx context.Context, diags *diag.Diagnostics, m *databaseModel) {
	rt := databaseKind.resourceType
	svc := readBillable(ctx, r.pd, diags, databaseKind, &m.billableBase)
	if diags.HasError() {
		return
	}
	if svc == nil {
		m.ID = types.StringNull()
		return
	}
	id := m.ID.ValueString()
	inst, err := r.pd.client.GetDataInstance(ctx, id)
	if err != nil {
		if svc.Status != "active" { // pending or suspended: keep what is known
			m.nullUnknowns()
			return
		}
		addAPIError(diags, "read database "+id, rt, err)
		return
	}
	readDataAccess(&m.dataAccess, inst)
	m.Engine, m.Version, m.Mode = types.StringValue(inst.Engine), types.StringValue(inst.Version), stringOrNull(inst.Mode)
	m.NetworkID, m.PrivateAddress = types.StringNull(), types.StringNull()
	if p := inst.Endpoints.Private; p != nil {
		m.NetworkID, m.PrivateAddress = types.StringValue(strings.ToLower(p.Network.ID)), stringOrNull(p.Address)
	}
	m.PublicAddress = types.StringNull()
	if p := inst.Endpoints.Public; p != nil {
		m.PublicAddress = stringOrNull(p.Address)
	}
	m.MaintenanceDay, m.MaintenanceHour = types.Int64Value(inst.Maintenance.DayOfWeek), types.Int64Value(inst.Maintenance.Hour)
	m.BackupHour, m.BackupKeepDaily = types.Int64Value(inst.BackupSettings.Hour), types.Int64Value(inst.BackupSettings.KeepDaily)
	params := map[string]string{}
	for k, v := range inst.Parameters {
		params[k] = paramString(v)
	}
	m.Parameters = stringMapValue(params)
	m.StorageGB = types.Int64Value(inst.Plan.DiskGb)
	m.EngineVersion, m.State = stringOrNull(inst.EngineVersion), types.StringValue(inst.State)
	m.AdminUser, m.InSync, m.ApplyError = stringOrNull(inst.AdminUser), types.BoolValue(inst.InSync), stringOrNull(inst.ApplyError)
	m.Port = types.Int64Null()
	if len(inst.Endpoints.Ports) > 0 {
		m.Port = types.Int64Value(inst.Endpoints.Ports[0])
	}
	m.Host, m.CACertificate = stringOrNull(firstNonEmpty(m.PrivateAddress.ValueString(), m.PublicAddress.ValueString(), inst.Endpoints.IPv4)), types.StringNull()
	conn, err := r.pd.client.GetDataConnection(ctx, id)
	if err != nil {
		addAPIError(diags, "read the connection details of database "+id, rt, err)
		return
	}
	m.CACertificate = stringOrNull(conn.CAPem)
	if c := firstConn(conn); c != nil {
		m.Host = stringOrNull(c.Host)
		if c.Port > 0 {
			m.Port = types.Int64Value(c.Port)
		}
	}
	if m.RestoreFromBackupID.IsUnknown() {
		m.RestoreFromBackupID = types.StringNull()
	}
}

// firstConn is the private endpoint, else the public one.
func firstConn(c *client.DataConnection) *client.DataConnectionInfo {
	if c.Private != nil {
		return c.Private
	}
	return c.Public
}

func (r *databaseResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st databaseModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &resp.Diagnostics, &st)
	if resp.Diagnostics.HasError() {
		return
	}
	if st.ID.IsNull() {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

func (r *databaseResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st databaseModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := st.ID.ValueString()
	unlock := r.pd.locks.Lock("service:" + id)
	defer unlock()
	r.apply(ctx, &resp.Diagnostics, id, &st, &plan)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = st.ID
	r.read(ctx, &resp.Diagnostics, &plan)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.ID.IsNull() {
		resp.Diagnostics.AddError("Database gone", "Database "+id+" disappeared while it was being changed.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *databaseResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st databaseModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	deleteBillable(ctx, r.pd, &resp.Diagnostics, databaseKind, &st.billableBase)
}

func (r *databaseResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := parseImportID(databaseKind.resourceType, req.ID, 1)
	if err != nil {
		addImportIDError(&resp.Diagnostics, databaseKind.resourceType, req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
}
