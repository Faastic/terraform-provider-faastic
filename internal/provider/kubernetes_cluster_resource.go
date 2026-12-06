// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() { registerResource(NewKubernetesClusterResource) }

var (
	_ resource.Resource                = (*k8sClusterResource)(nil)
	_ resource.ResourceWithConfigure   = (*k8sClusterResource)(nil)
	_ resource.ResourceWithImportState = (*k8sClusterResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*k8sClusterResource)(nil)
)

var k8sKind = billableKind{
	noun: "Kubernetes cluster", resourceType: "faastic_kubernetes_cluster", productType: "kubernetes",
	serviceTypes: []string{"kubernetes"}, example: "k8s-s",
}

// NewKubernetesClusterResource returns the faastic_kubernetes_cluster resource.
func NewKubernetesClusterResource() resource.Resource { return &k8sClusterResource{} }

type k8sClusterResource struct{ pd *providerData }

type k8sClusterModel struct {
	billableBase
	Version           types.String `tfsdk:"version"`
	NodeCount         types.Int64  `tfsdk:"node_count"`
	Hostname          types.String `tfsdk:"hostname"`
	NetworkID         types.String `tfsdk:"network_id"`
	APIAccess         types.String `tfsdk:"api_access"`
	APIAccessRules    types.Map    `tfsdk:"api_access_rules"`
	Ingress           types.Bool   `tfsdk:"ingress"`
	CertManager       types.Bool   `tfsdk:"cert_manager"`
	MaintenanceDay    types.Int64  `tfsdk:"maintenance_day"`
	MaintenanceHour   types.Int64  `tfsdk:"maintenance_hour"`
	AutoUpgrade       types.Bool   `tfsdk:"auto_upgrade"`
	VolumeLimitGB     types.Int64  `tfsdk:"volume_limit_gb"`
	LoadBalancerLimit types.Int64  `tfsdk:"load_balancer_limit"`
	AppBackups        types.Object `tfsdk:"app_backups"`
	State             types.String `tfsdk:"state"`
	Endpoint          types.String `tfsdk:"endpoint"`
	IPv4Address       types.String `tfsdk:"ipv4_address"`
	IPv6Address       types.String `tfsdk:"ipv6_address"`
	CACertificate     types.String `tfsdk:"ca_certificate"`
	RegistryHostname  types.String `tfsdk:"registry_hostname"`
	RegistryPublic    types.String `tfsdk:"registry_public_hostname"`
	Nodes             types.List   `tfsdk:"nodes"`
}

type k8sAppBackupsModel struct {
	Endpoint        types.String `tfsdk:"endpoint"`
	Region          types.String `tfsdk:"region"`
	Bucket          types.String `tfsdk:"bucket"`
	Prefix          types.String `tfsdk:"prefix"`
	AccessKeyID     types.String `tfsdk:"access_key_id"`
	SecretAccessKey types.String `tfsdk:"secret_access_key"`
	Hour            types.Int64  `tfsdk:"hour"`
	KeepDays        types.Int64  `tfsdk:"keep_days"`
	Volumes         types.Bool   `tfsdk:"volumes"`
}

// k8sNameRe is a cluster name as the order accepts it.
var k8sNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.-]*$`)

// objectAsOptions reads a nested object, leaving unknown parts unknown.
var objectAsOptions = basetypes.ObjectAsOptions{UnhandledNullAsEmpty: true, UnhandledUnknownAsEmpty: true}

var k8sNodeType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"name": types.StringType, "role": types.StringType, "state": types.StringType, "address": types.StringType, "version": types.StringType,
}}

var k8sAppBackupsType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"endpoint": types.StringType, "region": types.StringType, "bucket": types.StringType, "prefix": types.StringType,
	"access_key_id": types.StringType, "secret_access_key": types.StringType, "hour": types.Int64Type, "keep_days": types.Int64Type,
	"volumes": types.BoolType,
}}

func (r *k8sClusterResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_kubernetes_cluster"
}

func (r *k8sClusterResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keepS := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	keepI := []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}
	keepB := []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}
	a := billableAttributes(k8sKind)
	a["name"] = schema.StringAttribute{
		Required: true, MarkdownDescription: "Cluster name: letters, digits, spaces, `-`, `_`, `.`; at most 40. Renaming is not supported by the API yet (platform PLAN P17).",
		Validators: []validator.String{stringvalidator.LengthBetween(1, 40), stringvalidator.RegexMatches(k8sNameRe, "must start with a letter or digit and contain only letters, digits, spaces, - _ .")},
	}
	a["version"] = schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepS,
		MarkdownDescription: "Kubernetes version, e.g. `1.33.4`. Default: the platform's default. Raising it upgrades the cluster in " +
			"place (control plane first, then node by node) to a version the cluster offers (`data.faastic_kubernetes_cluster`); lowering is refused."}
	a["node_count"] = schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepI,
		Validators: []validator.Int64{int64validator.Between(1, 100)},
		MarkdownDescription: "Worker nodes, within the plan's range (from its included count, usually 3, to its maximum). Nodes above the " +
			"included count are billed extra (on credit per hour). Removed nodes are drained first. Default: the included count."}
	a["hostname"] = schema.StringAttribute{Optional: true,
		Validators:          []validator.String{stringvalidator.LengthBetween(3, 200), noSurroundingSpace()},
		MarkdownDescription: "Your own hostname for the API and registry, e.g. `k8s.example.com`; the DNS records follow when the zone is in your account. Unset: none."}
	a["network_id"] = schema.StringAttribute{Optional: true, Computed: true, Validators: []validator.String{uuidValidator()},
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown(), replaceUnlessImported()},
		MarkdownDescription: "An existing private network in the same location (not overlapping 10.42.0.0/16 and 10.43.0.0/16). Unset: the cluster creates its own. Changing it replaces the cluster."}
	a["api_access"] = schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepS,
		Validators:          []validator.String{stringvalidator.OneOf("anywhere", "list", "private")},
		MarkdownDescription: "Who may reach the Kubernetes API: `anywhere`, `list` (only `api_access_rules`) or `private` (the private network only). Unset: not managed."}
	a["api_access_rules"] = schema.MapAttribute{Optional: true, Computed: true, ElementType: types.StringType,
		PlanModifiers:       []planmodifier.Map{mapplanmodifier.UseStateForUnknown()},
		Validators:          []validator.Map{mapvalidator.SizeAtMost(50), mapvalidator.KeysAre(cidrValidator()), mapvalidator.ValueStringsAre(stringvalidator.LengthAtMost(60))},
		MarkdownDescription: "Ranges allowed when `api_access = \"list\"`: a map of canonical CIDR to a label (`\"\"` for none), e.g. `{ \"198.51.100.0/24\" = \"office\" }`. Unset: not managed.",
	}
	a["ingress"] = schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: keepB,
		MarkdownDescription: "Install the bundled ingress controller (Traefik). Default on."}
	a["cert_manager"] = schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: keepB,
		MarkdownDescription: "Install cert-manager. Default on."}
	a["maintenance_day"] = schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepI, Validators: []validator.Int64{int64validator.Between(0, 6)},
		MarkdownDescription: "Day of the weekly maintenance window, 0 = Sunday … 6 = Saturday. Unset: not managed."}
	a["maintenance_hour"] = schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepI, Validators: []validator.Int64{int64validator.Between(0, 23)},
		MarkdownDescription: "Start hour of the maintenance window, 0-23, Brussels time. Unset: not managed."}
	a["auto_upgrade"] = schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: keepB,
		MarkdownDescription: "Install patch releases in the maintenance window. With it on, also set `version` to unset (or follow it), or plans show the upgrade as drift."}
	a["volume_limit_gb"] = schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepI, Validators: []validator.Int64{int64validator.AtLeast(1)},
		MarkdownDescription: "The most GB the cluster's persistent volumes may take together (a guard against a runaway claim; volumes are billed per GB). Unset: not managed."}
	a["load_balancer_limit"] = schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepI, Validators: []validator.Int64{int64validator.AtLeast(0)},
		MarkdownDescription: "How many Services may get a dedicated load balancer (`lb.faastic.com/dedicated: \"true\"`), each billed as an add-on; 0 turns them off. Unset: not managed."}
	a["app_backups"] = schema.SingleNestedAttribute{Optional: true,
		MarkdownDescription: "Daily app backups (Velero) to your own S3 bucket. Unset: off. The secret key is stored in the state (sensitive).",
		Attributes: map[string]schema.Attribute{
			"endpoint":          schema.StringAttribute{Required: true, MarkdownDescription: "S3 endpoint URL, e.g. `https://s3.example.com`."},
			"region":            schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "S3 region."},
			"bucket":            schema.StringAttribute{Required: true, MarkdownDescription: "Bucket."},
			"prefix":            schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Path prefix in the bucket."},
			"access_key_id":     schema.StringAttribute{Required: true, MarkdownDescription: "Access key id."},
			"secret_access_key": schema.StringAttribute{Required: true, Sensitive: true, MarkdownDescription: "Secret key."},
			"hour":              schema.Int64Attribute{Optional: true, Computed: true, Validators: []validator.Int64{int64validator.Between(0, 23)}, MarkdownDescription: "Hour of the daily backup, Brussels time."},
			"keep_days":         schema.Int64Attribute{Optional: true, Computed: true, Validators: []validator.Int64{int64validator.Between(1, 365)}, MarkdownDescription: "Days a backup is kept."},
			"volumes":           schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Also back up persistent volumes (default true)."},
		}}
	c := func(d string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: d}
	}
	a["state"] = c("Cluster state: `creating`, `running`, `updating`, `degraded`, `failed`, `suspended`.")
	a["endpoint"] = schema.StringAttribute{Computed: true, PlanModifiers: keepS, MarkdownDescription: "Kubernetes API URL."}
	a["ipv4_address"] = schema.StringAttribute{Computed: true, PlanModifiers: keepS, MarkdownDescription: "Public IPv4 of the cluster's load balancer."}
	a["ipv6_address"] = c("Public IPv6 of the cluster's load balancer, where the location has IPv6.")
	a["ca_certificate"] = schema.StringAttribute{Computed: true, PlanModifiers: keepS, MarkdownDescription: "PEM CA of the Kubernetes API."}
	a["registry_hostname"] = schema.StringAttribute{Computed: true, PlanModifiers: keepS, MarkdownDescription: "The registry's name inside the cluster."}
	a["registry_public_hostname"] = c("The registry's public name, with `hostname` set.")
	a["nodes"] = schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The cluster's VMs.",
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"name": c("VM name."), "role": c("`control_plane`, `node`, `registry` or `storage`."), "state": c("VM state."),
			"address": c("Private address."), "version": c("Kubernetes version on the VM."),
		}}}
	resp.Schema = schema.Schema{
		MarkdownDescription: billableDescription(k8sKind, "A managed Kubernetes cluster (k3s): control plane, worker nodes, a private registry and a load balancer, in one plan.") +
			"\n\nCreate is ordered through the cart and waits until the cluster runs (up to 30 minutes). Connect the `kubernetes` and " +
			"`helm` providers with the ephemeral `faastic_kubernetes_kubeconfig` (Terraform 1.10+): no long-lived credential lands in the state.\n\n" +
			"Destroy terminates the cluster at once. Volumes and load balancers created from inside the cluster go with it.",
		Attributes: a,
	}
}

func (r *k8sClusterResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// versionLess compares dotted versions numerically ("1.33.4" < "1.34.0").
func versionLess(a, b string) bool {
	pa, pb := strings.Split(strings.TrimPrefix(a, "v"), "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(strings.SplitN(pa[i], "+", 2)[0])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(strings.SplitN(pb[i], "+", 2)[0])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

func (r *k8sClusterResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	var st, plan *k8sClusterModel
	if !req.State.Raw.IsNull() {
		st = &k8sClusterModel{}
		resp.Diagnostics.Append(req.State.Get(ctx, st)...)
	}
	if !req.Plan.Raw.IsNull() {
		plan = &k8sClusterModel{}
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
	if pid := billablePlan(ctx, r.pd, &resp.Diagnostics, k8sKind, sb, pb, len(resp.RequiresReplace) > 0); pid != "" {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("product_id"), pid)...)
	}
	// The API endpoint follows the hostname.
	if st != nil && plan != nil && !plan.Hostname.Equal(st.Hostname) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("endpoint"), types.StringUnknown())...)
	}
	if st == nil || plan == nil || plan.Version.IsUnknown() || plan.Version.IsNull() || st.Version.IsNull() {
		return
	}
	if versionLess(plan.Version.ValueString(), st.Version.ValueString()) {
		resp.Diagnostics.AddAttributeError(path.Root("version"), "Kubernetes cannot be downgraded",
			fmt.Sprintf("The cluster runs %s; a version can only go up.", st.Version.ValueString()))
	}
}

func (r *k8sClusterResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan k8sClusterModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()
	cat, err := r.pd.getCatalog(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "read the catalog", k8sKind.resourceType, err)
		return
	}
	product, err := resolveProduct(cat, k8sKind.productType, plan.Product.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("product"), "Unknown product", err.Error())
		return
	}
	zone, err := resolveZone(cat, plan.Zone.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("zone"), "Unknown location", err.Error())
		return
	}
	order := &client.K8sOrderInput{
		Name: plan.Name.ValueString(), Hostname: plan.Hostname.ValueString(), Version: knownString(plan.Version),
		NodeCount: knownInt(plan.NodeCount), NetworkID: knownString(plan.NetworkID), APIAccess: knownString(plan.APIAccess),
	}
	order.APIRules = r.rules(ctx, &resp.Diagnostics, plan.APIAccessRules)
	if !plan.Ingress.IsUnknown() || !plan.CertManager.IsUnknown() {
		order.Addons = &client.K8sAddons{Ingress: knownBool(plan.Ingress), CertManager: knownBool(plan.CertManager)}
	}
	if resp.Diagnostics.HasError() {
		return
	}
	res, err := r.pd.client.CartCheckout(ctx, client.NewIdempotencyKey(), client.CartCheckoutInput{
		AcceptTerms: true, PayWith: plan.Billing.ValueString(), ProjectID: plan.ProjectID.ValueString(),
		Items: []client.CartItem{{Kind: "service", ProductID: productIDUnlessSlug(product), ProductSlug: product.Slug, Period: "monthly",
			Label: plan.Name.ValueString(), ZoneID: zone.ID, Kubernetes: order}},
	})
	if err != nil {
		addOrderError(&resp.Diagnostics, "Kubernetes cluster "+plan.Name.ValueString()+" ("+product.Name+")", k8sKind.resourceType, err)
		return
	}
	id := ""
	for _, s := range res.Services {
		if s.Type == "kubernetes" {
			id = strings.ToLower(s.ID)
		}
	}
	if id == "" {
		resp.Diagnostics.AddError("Cluster not in the order", "The cart checkout returned no kubernetes service. This is a bug; open a ticket.")
		return
	}
	plan.ID, plan.ProductID = types.StringValue(id), types.StringValue(strings.ToLower(product.ID))
	fail := func() {
		m := plan
		m.nullUnknowns()
		resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
	}
	if err := waitProvisioned(ctx, r.pd, id); err != nil {
		addAPIError(&resp.Diagnostics, "wait for cluster "+plan.Name.ValueString(), k8sKind.resourceType, err)
		fail()
		return
	}
	if err := waitK8sIdle(ctx, r.pd, id); err != nil {
		addAPIError(&resp.Diagnostics, "wait for cluster "+plan.Name.ValueString(), k8sKind.resourceType, err)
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

func knownString(v types.String) string {
	if v.IsNull() || v.IsUnknown() {
		return ""
	}
	return v.ValueString()
}

func knownInt(v types.Int64) int64 {
	if v.IsNull() || v.IsUnknown() {
		return 0
	}
	return v.ValueInt64()
}

func knownBool(v types.Bool) *bool {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	b := v.ValueBool()
	return &b
}

func (r *k8sClusterResource) rules(ctx context.Context, diags *diag.Diagnostics, m types.Map) []client.K8sAPIRule {
	if m.IsNull() || m.IsUnknown() {
		return nil
	}
	in := map[string]string{}
	diags.Append(m.ElementsAs(ctx, &in, false)...)
	cidrs := make([]string, 0, len(in))
	for c := range in {
		cidrs = append(cidrs, c)
	}
	sort.Strings(cidrs)
	out := make([]client.K8sAPIRule, 0, len(in))
	for _, c := range cidrs {
		rule := client.K8sAPIRule{CIDR: c}
		if l := in[c]; l != "" {
			rule.Label = &l
		}
		out = append(out, rule)
	}
	return out
}

// waitK8sIdle polls the cluster until it runs with no task in progress;
// failed is permanent.
func waitK8sIdle(ctx context.Context, pd *providerData, id string) error {
	return pd.client.Poll(ctx, client.PollOptions{Interval: pd.pollInterval, What: "cluster " + id + " to be running"},
		func(ctx context.Context) (bool, string, error) {
			c, err := pd.client.GetK8sCluster(ctx, id)
			if err != nil {
				return false, "", err
			}
			if c.State == client.K8sStateFailed {
				msg := "the cluster's last task failed"
				if c.StateDetail != "" {
					msg += ": " + c.StateDetail
				}
				return false, "", &client.PermanentError{Msg: msg + ". Retry it in the portal, or open a ticket"}
			}
			idle := c.Task == nil && (c.State == client.K8sStateRunning || c.State == client.K8sStateDegraded)
			status := c.State
			if c.Task != nil {
				status += " (" + c.Task.Summary + ")"
			}
			return idle, status, nil
		})
}

func (m *k8sClusterModel) nullUnknowns() {
	m.billableBase.nullUnknowns()
	for _, v := range []*types.String{&m.Version, &m.NetworkID, &m.APIAccess, &m.State, &m.Endpoint, &m.IPv4Address, &m.IPv6Address,
		&m.CACertificate, &m.RegistryHostname, &m.RegistryPublic} {
		if v.IsUnknown() {
			*v = types.StringNull()
		}
	}
	for _, v := range []*types.Int64{&m.NodeCount, &m.MaintenanceDay, &m.MaintenanceHour, &m.VolumeLimitGB, &m.LoadBalancerLimit} {
		if v.IsUnknown() {
			*v = types.Int64Null()
		}
	}
	for _, v := range []*types.Bool{&m.Ingress, &m.CertManager, &m.AutoUpgrade} {
		if v.IsUnknown() {
			*v = types.BoolNull()
		}
	}
	if m.APIAccessRules.IsUnknown() {
		m.APIAccessRules = types.MapNull(types.StringType)
	}
	if m.Nodes.IsUnknown() {
		m.Nodes = types.ListNull(k8sNodeType)
	}
	if m.AppBackups.IsUnknown() {
		m.AppBackups = types.ObjectNull(k8sAppBackupsType.AttrTypes)
	}
}

// apply brings the cluster to the plan; st is nil right after create (the
// order already set version, nodes, hostname, network, API access and
// add-ons).
func (r *k8sClusterResource) apply(ctx context.Context, diags *diag.Diagnostics, id string, st, plan *k8sClusterModel) {
	rt := k8sKind.resourceType
	var sb *billableBase
	if st != nil {
		sb = &st.billableBase
	}
	applyBillableSettings(ctx, r.pd, diags, k8sKind, id, sb, &plan.billableBase)
	if diags.HasError() {
		return
	}
	cur, err := r.pd.client.GetK8sCluster(ctx, id)
	if err != nil {
		addAPIError(diags, "read cluster "+id, rt, err)
		return
	}
	busy := false // an asynchronous task was started: wait before the next one
	wait := func() bool {
		if !busy {
			return true
		}
		busy = false
		if err := waitK8sIdle(ctx, r.pd, id); err != nil {
			addAPIError(diags, "wait for cluster "+id, rt, err)
			return false
		}
		return true
	}
	// Settings: maintenance, auto-upgrade, add-ons (PATCH).
	var set client.K8sSettings
	if v := knownBool(plan.AutoUpgrade); v != nil && *v != cur.AutoUpgrade {
		set.AutoUpgrade = v
	}
	day, hour := cur.Maintenance.DayOfWeek, cur.Maintenance.Hour
	if v := knownInt(plan.MaintenanceDay); !plan.MaintenanceDay.IsNull() && !plan.MaintenanceDay.IsUnknown() {
		day = v
	}
	if v := knownInt(plan.MaintenanceHour); !plan.MaintenanceHour.IsNull() && !plan.MaintenanceHour.IsUnknown() {
		hour = v
	}
	if day != cur.Maintenance.DayOfWeek || hour != cur.Maintenance.Hour {
		set.Maintenance = &struct {
			DayOfWeek int64 `json:"dayOfWeek"`
			Hour      int64 `json:"hour"`
		}{day, hour}
	}
	ing, cm := knownBool(plan.Ingress), knownBool(plan.CertManager)
	if (ing != nil && *ing != cur.Addons.Ingress) || (cm != nil && *cm != cur.Addons.CertManager) {
		set.Addons = &client.K8sAddons{Ingress: ing, CertManager: cm}
		busy = true
	}
	if set.AutoUpgrade != nil || set.Maintenance != nil || set.Addons != nil {
		if _, err := r.pd.client.PatchK8sCluster(ctx, id, set); err != nil {
			addAPIError(diags, "change the settings of cluster "+id, rt, err)
			return
		}
	}
	if !wait() {
		return
	}
	// Who may reach the API.
	if mode := knownString(plan.APIAccess); mode != "" || (!plan.APIAccessRules.IsNull() && !plan.APIAccessRules.IsUnknown()) {
		acc, err := r.pd.client.GetK8sAPIAccess(ctx, id)
		if err != nil {
			addAPIError(diags, "read the API access of cluster "+id, rt, err)
			return
		}
		want := client.K8sAPIAccess{Mode: acc.Mode, Rules: acc.Rules}
		if mode != "" {
			want.Mode = mode
		}
		if rules := r.rules(ctx, diags, plan.APIAccessRules); !plan.APIAccessRules.IsNull() && !plan.APIAccessRules.IsUnknown() {
			want.Rules = rules
		}
		if want.Mode != acc.Mode || !sameRules(want.Rules, acc.Rules) {
			if _, err := r.pd.client.SetK8sAPIAccess(ctx, id, want); err != nil {
				addAPIError(diags, "set the API access of cluster "+id, rt, err)
				return
			}
		}
	}
	// Hostname.
	if st != nil && plan.Hostname.ValueString() != cur.Hostname {
		if _, err := r.pd.client.SetK8sHostname(ctx, id, plan.Hostname.ValueString()); err != nil {
			addAPIError(diags, "set the hostname of cluster "+id, rt, err)
			return
		}
		busy = true
	}
	if !wait() {
		return
	}
	// Upgrade, then scale.
	if v := knownString(plan.Version); v != "" && v != cur.Version {
		if _, err := r.pd.client.UpgradeK8s(ctx, id, v); err != nil {
			addAPIError(diags, "upgrade cluster "+id+" to "+v, rt, err)
			return
		}
		busy = true
	}
	if !wait() {
		return
	}
	if n := knownInt(plan.NodeCount); n > 0 && n != cur.NodeCount {
		if _, err := r.pd.client.SetK8sNodeCount(ctx, id, n); err != nil {
			addAPIError(diags, fmt.Sprintf("scale cluster %s to %d nodes", id, n), rt, err)
			return
		}
		busy = true
	}
	if !wait() {
		return
	}
	// Limits.
	if v := knownInt(plan.LoadBalancerLimit); !plan.LoadBalancerLimit.IsNull() && !plan.LoadBalancerLimit.IsUnknown() &&
		(cur.Caps.ExtraLoadBalancers == nil || *cur.Caps.ExtraLoadBalancers != v) {
		if err := r.pd.client.SetK8sLoadBalancerLimit(ctx, id, v); err != nil {
			addAPIError(diags, "set the load balancer limit of cluster "+id, rt, err)
			return
		}
	}
	if v := knownInt(plan.VolumeLimitGB); v > 0 {
		sto, err := r.pd.client.GetK8sStorage(ctx, id)
		if err != nil {
			addAPIError(diags, "read the storage of cluster "+id, rt, err)
			return
		}
		if sto.MaxGb != v {
			if err := r.pd.client.SetK8sVolumeLimit(ctx, id, v); err != nil {
				addAPIError(diags, "set the volume limit of cluster "+id, rt, err)
				return
			}
		}
	}
	r.applyAppBackups(ctx, diags, id, st, plan)
	if diags.HasError() {
		return
	}
	busy = true
	wait()
}

// sameRules compares rule sets, ignoring order.
func sameRules(a, b []client.K8sAPIRule) bool {
	if len(a) != len(b) {
		return false
	}
	label := func(r client.K8sAPIRule) string {
		if r.Label == nil {
			return ""
		}
		return *r.Label
	}
	want := map[string]string{}
	for _, r := range a {
		want[r.CIDR] = label(r)
	}
	for _, r := range b {
		if l, ok := want[r.CIDR]; !ok || l != label(r) {
			return false
		}
	}
	return true
}

func (r *k8sClusterResource) applyAppBackups(ctx context.Context, diags *diag.Diagnostics, id string, st, plan *k8sClusterModel) {
	if st != nil && plan.AppBackups.Equal(st.AppBackups) {
		return
	}
	if plan.AppBackups.IsNull() {
		if st == nil || st.AppBackups.IsNull() {
			return
		}
		if err := r.pd.client.SetK8sAppBackups(ctx, id, client.K8sAppBackupsInput{Enabled: false}); err != nil {
			addAPIError(diags, "switch off app backups of cluster "+id, k8sKind.resourceType, err)
		}
		return
	}
	if plan.AppBackups.IsUnknown() {
		return
	}
	var b k8sAppBackupsModel
	diags.Append(plan.AppBackups.As(ctx, &b, objectAsOptions)...)
	in := client.K8sAppBackupsInput{Enabled: true, Volumes: knownBool(b.Volumes), S3: &client.K8sAppBackupsS3{
		Endpoint: b.Endpoint.ValueString(), Region: knownString(b.Region), Bucket: b.Bucket.ValueString(), Prefix: knownString(b.Prefix),
		AccessKeyID: b.AccessKeyID.ValueString(), SecretAccessKey: b.SecretAccessKey.ValueString(),
	}}
	hour, keep := knownInt(b.Hour), knownInt(b.KeepDays)
	if b.Hour.IsNull() || b.Hour.IsUnknown() {
		hour = 2
	}
	if keep == 0 {
		keep = 7
	}
	in.Schedule = &client.K8sAppBackupsSchedule{Hour: hour, KeepDays: keep}
	if err := r.pd.client.SetK8sAppBackups(ctx, id, in); err != nil {
		addAPIError(diags, "set app backups of cluster "+id, k8sKind.resourceType, err)
	}
}

// read fills m from the API; it reports gone by setting m.ID to null.
func (r *k8sClusterResource) read(ctx context.Context, diags *diag.Diagnostics, m *k8sClusterModel) {
	rt := k8sKind.resourceType
	svc := readBillable(ctx, r.pd, diags, k8sKind, &m.billableBase)
	if diags.HasError() {
		return
	}
	if svc == nil {
		m.ID = types.StringNull()
		return
	}
	id := m.ID.ValueString()
	c, err := r.pd.client.GetK8sCluster(ctx, id)
	if err != nil {
		if svc.Status != "active" {
			m.nullUnknowns()
			return
		}
		addAPIError(diags, "read cluster "+id, rt, err)
		return
	}
	m.Name = types.StringValue(firstNonEmpty(c.Name, svc.Name, svc.Label))
	m.Version, m.NodeCount, m.State = types.StringValue(c.Version), types.Int64Value(c.NodeCount), types.StringValue(c.State)
	m.Hostname = stringOrNull(c.Hostname)
	m.NetworkID = types.StringNull()
	if c.PrivateNetwork != nil {
		m.NetworkID = types.StringValue(strings.ToLower(c.PrivateNetwork.ID))
	}
	m.Ingress, m.CertManager = types.BoolValue(c.Addons.Ingress), types.BoolValue(c.Addons.CertManager)
	m.MaintenanceDay, m.MaintenanceHour = types.Int64Value(c.Maintenance.DayOfWeek), types.Int64Value(c.Maintenance.Hour)
	m.AutoUpgrade = types.BoolValue(c.AutoUpgrade)
	m.LoadBalancerLimit = types.Int64Value(0)
	if c.Caps.ExtraLoadBalancers != nil {
		m.LoadBalancerLimit = types.Int64Value(*c.Caps.ExtraLoadBalancers)
	}
	m.Endpoint, m.IPv4Address, m.IPv6Address = stringOrNull(c.Endpoint), stringOrNull(c.PublicIPv4), stringOrNull(c.PublicIPv6)
	m.CACertificate = stringOrNull(c.APICaPem)
	m.RegistryHostname, m.RegistryPublic = stringOrNull(c.Registry.InternalName), stringOrNull(c.Registry.PublicName)
	nodes := make([]attr.Value, 0, len(c.Nodes))
	for _, n := range c.Nodes {
		nodes = append(nodes, types.ObjectValueMust(k8sNodeType.AttrTypes, map[string]attr.Value{
			"name": types.StringValue(n.Name), "role": types.StringValue(n.Role), "state": types.StringValue(n.State),
			"address": stringOrNull(n.Address), "version": stringOrNull(n.Version),
		}))
	}
	m.Nodes = types.ListValueMust(k8sNodeType, nodes)
	acc, err := r.pd.client.GetK8sAPIAccess(ctx, id)
	if err != nil {
		addAPIError(diags, "read the API access of cluster "+id, rt, err)
		return
	}
	m.APIAccess = types.StringValue(acc.Mode)
	rules := make(map[string]attr.Value, len(acc.Rules))
	for _, x := range acc.Rules {
		label := ""
		if x.Label != nil {
			label = *x.Label
		}
		rules[x.CIDR] = types.StringValue(label)
	}
	m.APIAccessRules = types.MapValueMust(types.StringType, rules)
	sto, err := r.pd.client.GetK8sStorage(ctx, id)
	if err != nil {
		addAPIError(diags, "read the storage of cluster "+id, rt, err)
		return
	}
	m.VolumeLimitGB = types.Int64Value(sto.MaxGb)
	ab, err := r.pd.client.GetK8sAppBackups(ctx, id)
	if err != nil {
		addAPIError(diags, "read app backups of cluster "+id, rt, err)
		return
	}
	m.AppBackups = r.appBackupsValue(ctx, diags, ab, m.AppBackups)
}

// appBackupsValue renders the API's app backup settings; the secret key is
// never returned, so it comes from the state.
func (r *k8sClusterResource) appBackupsValue(ctx context.Context, diags *diag.Diagnostics, ab *client.K8sAppBackups, prev types.Object) types.Object {
	if !ab.Enabled || ab.S3 == nil {
		return types.ObjectNull(k8sAppBackupsType.AttrTypes)
	}
	secret := types.StringNull()
	if !prev.IsNull() && !prev.IsUnknown() {
		var p k8sAppBackupsModel
		diags.Append(prev.As(ctx, &p, objectAsOptions)...)
		secret = p.SecretAccessKey
	}
	hour, keep := types.Int64Null(), types.Int64Null()
	if ab.Schedule != nil {
		hour, keep = types.Int64Value(ab.Schedule.Hour), types.Int64Value(ab.Schedule.KeepDays)
	}
	return types.ObjectValueMust(k8sAppBackupsType.AttrTypes, map[string]attr.Value{
		"endpoint": types.StringValue(ab.S3.Endpoint), "region": types.StringValue(ab.S3.Region), "bucket": types.StringValue(ab.S3.Bucket),
		"prefix": types.StringValue(ab.S3.Prefix), "access_key_id": types.StringValue(ab.S3.AccessKeyID), "secret_access_key": secret,
		"hour": hour, "keep_days": keep, "volumes": types.BoolValue(ab.Volumes),
	})
}

func (r *k8sClusterResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st k8sClusterModel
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

func (r *k8sClusterResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st k8sClusterModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()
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
		resp.Diagnostics.AddError("Cluster gone", "Cluster "+id+" disappeared while it was being changed.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *k8sClusterResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st k8sClusterModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()
	deleteBillable(ctx, r.pd, &resp.Diagnostics, k8sKind, &st.billableBase)
}

func (r *k8sClusterResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := parseImportID(k8sKind.resourceType, req.ID, 1)
	if err != nil {
		addImportIDError(&resp.Diagnostics, k8sKind.resourceType, req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
}
