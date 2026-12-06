// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() { registerResource(NewServerResource) }

var (
	_ resource.Resource                = (*serverResource)(nil)
	_ resource.ResourceWithConfigure   = (*serverResource)(nil)
	_ resource.ResourceWithImportState = (*serverResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*serverResource)(nil)
)

// NewServerResource returns the faastic_server resource.
func NewServerResource() resource.Resource { return &serverResource{} }

type serverResource struct{ pd *providerData }

type serverModel struct {
	ID                types.String `tfsdk:"id"`
	ProjectID         types.String `tfsdk:"project_id"`
	Product           types.String `tfsdk:"product"`
	ProductID         types.String `tfsdk:"product_id"`
	Zone              types.String `tfsdk:"zone"`
	Image             types.String `tfsdk:"image"`
	Name              types.String `tfsdk:"name"`
	Billing           types.String `tfsdk:"billing"`
	AcceptTerms       types.Bool   `tfsdk:"accept_terms"`
	SSHKeys           types.List   `tfsdk:"ssh_keys"`
	PowerState        types.String `tfsdk:"power_state"`
	IPv6              types.Bool   `tfsdk:"ipv6"`
	ReverseDNS        types.String `tfsdk:"reverse_dns"`
	Labels            types.Map    `tfsdk:"labels"`
	DeleteProtection  types.Bool   `tfsdk:"delete_protection"`
	RebuildProtection types.Bool   `tfsdk:"rebuild_protection"`
	Status            types.String `tfsdk:"status"`
	IPv4Address       types.String `tfsdk:"ipv4_address"`
	IPv6Address       types.String `tfsdk:"ipv6_address"`
	CurrentPTR        types.String `tfsdk:"reverse_dns_current"`
	PaidThrough       types.String `tfsdk:"paid_through"`
	CancelAtPeriodEnd types.Bool   `tfsdk:"cancel_at_period_end"`
}

func (r *serverResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server"
}

func (r *serverResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	a := map[string]schema.Attribute{
		"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Service UUID.", PlanModifiers: keep},
		"project_id": schema.StringAttribute{
			Required: true, MarkdownDescription: "Project UUID. Changing it replaces the server.",
			Validators: []validator.String{uuidValidator()}, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
		},
		"product": schema.StringAttribute{
			Required: true,
			MarkdownDescription: "The plan: its slug (e.g. `vps-s2`), id or exact name. On `credit` or `postpaid` a change " +
				"applies in place at once: the hours so far are billed at the old rate, the new rate applies from the next hour, " +
				"the server is resized (a smaller disk is refused), and an upgrade needs 24 hours of the new rate in credit (or " +
				"room under the post-pay limit). On a `subscription` change the plan in the portal.",
		},
		"product_id": schema.StringAttribute{Computed: true, MarkdownDescription: "UUID of the plan.", PlanModifiers: keep},
		"zone": schema.StringAttribute{
			Required: true, MarkdownDescription: "Location slug, e.g. `be-ghe-1`. Changing it replaces the server.",
			PlanModifiers: []planmodifier.String{replaceUnlessImported()},
		},
		"image": schema.StringAttribute{
			Required: true, MarkdownDescription: "OS image slug, e.g. `ubuntu-24.04`. Changing it replaces the server " +
				"(all data is lost). Only used to create: after an import the configured value is recorded.",
			PlanModifiers: []planmodifier.String{replaceUnlessImported()},
		},
		"name": schema.StringAttribute{
			Required: true, MarkdownDescription: "Display name, at most 63 characters; also the host name at create. Renamed in place: " +
				"the host name inside the running machine is not changed.",
			Validators: []validator.String{stringvalidator.LengthBetween(1, 63), noSurroundingSpace()},
		},
		"billing":      billingAttribute(),
		"accept_terms": acceptTermsAttribute(),
		"ssh_keys": schema.ListAttribute{
			Optional: true, Computed: true, ElementType: types.StringType,
			MarkdownDescription: "SSH public keys for the login user. A change is installed on the server's next restart. " +
				"Unset: not managed.",
			Validators:    []validator.List{listvalidator.SizeAtLeast(1), listvalidator.ValueStringsAre(stringvalidator.LengthAtLeast(16))},
			PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
		},
		"power_state": schema.StringAttribute{
			Optional: true, Computed: true, Default: stringdefault.StaticString("running"),
			MarkdownDescription: "`running` or `stopped`. A stopped server on credit is billed at 20% of its hourly price.",
			Validators:          []validator.String{stringvalidator.OneOf("running", "stopped")},
		},
		"ipv6": schema.BoolAttribute{
			Optional: true, Computed: true, MarkdownDescription: "An IPv6 /64 for the server, applied on its next restart. Unset: not managed.",
			PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		},
		"reverse_dns": schema.StringAttribute{
			Optional: true,
			MarkdownDescription: "Requested PTR name for the IPv4 address, a full host name. Our team sets it through a " +
				"support ticket (the reverse zones are delegated by the IP range holder, so there is no direct API): the request " +
				"is recorded at once, the record goes live later. Asking again for the same name opens no new ticket. Unset: not managed.",
			Validators: []validator.String{stringvalidator.LengthBetween(1, 253), noSurroundingSpace()},
		},
		"labels": schema.MapAttribute{
			Optional: true, Computed: true, ElementType: types.StringType, MarkdownDescription: "Labels (at most 20). Unset: not managed.",
			PlanModifiers: []planmodifier.Map{mapplanmodifier.UseStateForUnknown()},
		},
		"delete_protection": schema.BoolAttribute{
			Optional: true, Computed: true, MarkdownDescription: "Blocks cancelling and destroying. Unset: not managed.",
			PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		},
		"rebuild_protection": schema.BoolAttribute{
			Optional: true, Computed: true, MarkdownDescription: "Blocks reinstall, snapshot rollback and backup restore. Unset: not managed.",
			PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		},
		"status":              schema.StringAttribute{Computed: true, MarkdownDescription: "Service status, e.g. `active` or `suspended`."},
		"ipv4_address":        schema.StringAttribute{Computed: true, MarkdownDescription: "Public IPv4 address.", PlanModifiers: keep},
		"ipv6_address":        schema.StringAttribute{Computed: true, MarkdownDescription: "IPv6 address, when `ipv6` is on."},
		"reverse_dns_current": schema.StringAttribute{Computed: true, MarkdownDescription: "The PTR name last requested for the IPv4 address (recorded at once; set live by support)."},
	}
	billingTimeAttributes(a)
	resp.Schema = schema.Schema{
		MarkdownDescription: "A cloud server.\n\n" +
			"**Create** orders it on prepaid credit or post-pay (`billing`), with `accept_terms = true`; it is billed per " +
			"hour and Terraform waits until it runs. Not enough credit fails the plan's apply with the shortfall.\n\n" +
			"**Import** works for every server, also one on a subscription. Terraform then manages its power state, SSH keys, " +
			"IPv6, labels and protection, but never destroys or replaces it: cancel subscriptions in the portal.\n\n" +
			"**Destroy** of a `credit` or `postpaid` server terminates it at once and deletes its data.\n\n" +
			"The initial password is never stored; use `ssh_keys`, or `data.faastic_server_credentials`.",
		Attributes: a,
	}
}

func (r *serverResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *serverResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	var st serverModel
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	}
	if req.Plan.Raw.IsNull() { // destroy
		if st.Billing.ValueString() == billingSubscription {
			refuseSubscriptionDestroy(&resp.Diagnostics, "Server", st.Name.ValueString(), st.PaidThrough.ValueString(), false)
		}
		return
	}
	var plan serverModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if req.State.Raw.IsNull() { // create
		checkCreateBilling(&resp.Diagnostics, plan.Billing, plan.AcceptTerms)
		return
	}
	if len(resp.RequiresReplace) > 0 && st.Billing.ValueString() == billingSubscription {
		refuseSubscriptionDestroy(&resp.Diagnostics, "Server", st.Name.ValueString(), st.PaidThrough.ValueString(), true)
	}
	if !plan.Billing.IsUnknown() && plan.Billing.ValueString() != st.Billing.ValueString() {
		resp.Diagnostics.AddAttributeError(path.Root("billing"), "Billing cannot be switched yet",
			fmt.Sprintf("This server is billed as %q. Switching between credit and subscription is not supported by the API yet "+
				"(platform PLAN P9); set billing = %q.", st.Billing.ValueString(), st.Billing.ValueString()))
	}
	if !plan.Product.IsUnknown() && plan.Product.ValueString() != st.Product.ValueString() && r.pd != nil {
		cat, err := r.pd.getCatalog(ctx)
		if err != nil {
			addAPIError(&resp.Diagnostics, "read the catalog", "", err)
			return
		}
		p, err := resolveProduct(cat, "vps", plan.Product.ValueString())
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("product"), "Unknown product", err.Error())
			return
		}
		if !strings.EqualFold(p.ID, st.ProductID.ValueString()) {
			if pid := planChangeAllowed(&resp.Diagnostics, "server", true, st.Billing.ValueString(), p.ID); pid != "" {
				resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("product_id"), pid)...)
			}
		}
	}
}

func (r *serverResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan serverModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()
	cat, err := r.pd.getCatalog(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "read the catalog", "faastic_server", err)
		return
	}
	product, err := resolveProduct(cat, "vps", plan.Product.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("product"), "Unknown product", err.Error())
		return
	}
	zone, err := resolveZone(cat, plan.Zone.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("zone"), "Unknown location", err.Error())
		return
	}
	image, err := resolveImage(cat, plan.Image.ValueString(), zone.ID)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("image"), "Unknown image", err.Error())
		return
	}
	var keys []string
	if !plan.SSHKeys.IsNull() && !plan.SSHKeys.IsUnknown() {
		resp.Diagnostics.Append(plan.SSHKeys.ElementsAs(ctx, &keys, false)...)
	}
	order, err := r.pd.client.Order(ctx, client.NewIdempotencyKey(), client.OrderInput{
		AcceptTerms: true, PayWith: plan.Billing.ValueString(), ProjectID: plan.ProjectID.ValueString(),
		ProductID: productIDUnlessSlug(product), ProductSlug: product.Slug, Period: "monthly", OSTemplateID: image.ID, ZoneID: zone.ID,
		Label: plan.Name.ValueString(), SSHKey: strings.Join(keys, "\n"),
	})
	if err != nil {
		addOrderError(&resp.Diagnostics, "server "+plan.Name.ValueString()+" ("+product.Name+")", "faastic_server", err)
		return
	}
	id := strings.ToLower(order.Service.ID)
	plan.ID, plan.ProductID = types.StringValue(id), types.StringValue(strings.ToLower(product.ID))
	// From here on the server exists: an error leaves it in the state
	// (tainted), never orders it a second time.
	saveUnknownsAsNull := func() {
		m := plan
		for _, v := range []*types.String{&m.Status, &m.IPv4Address, &m.IPv6Address, &m.CurrentPTR, &m.PaidThrough} {
			if v.IsUnknown() {
				*v = types.StringNull()
			}
		}
		for _, v := range []*types.Bool{&m.IPv6, &m.DeleteProtection, &m.RebuildProtection, &m.CancelAtPeriodEnd} {
			if v.IsUnknown() {
				*v = types.BoolNull()
			}
		}
		if m.SSHKeys.IsUnknown() {
			m.SSHKeys = types.ListNull(types.StringType)
		}
		if m.Labels.IsUnknown() {
			m.Labels = types.MapNull(types.StringType)
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
	}
	if err := waitProvisioned(ctx, r.pd, id); err != nil {
		saveUnknownsAsNull()
		addAPIError(&resp.Diagnostics, "wait for server "+plan.Name.ValueString(), "faastic_server", err)
		return
	}
	if r.applyDay2(ctx, &resp.Diagnostics, id, nil, &plan); resp.Diagnostics.HasError() {
		saveUnknownsAsNull()
		return
	}
	if r.read(ctx, &resp.Diagnostics, &plan); resp.Diagnostics.HasError() {
		saveUnknownsAsNull()
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// applyDay2 brings power, IPv6, keys, labels, protection and reverse DNS to
// the plan. st is nil right after create (the order set the keys).
func (r *serverResource) applyDay2(ctx context.Context, diags interface {
	AddError(string, string)
	HasError() bool
}, id string, st, plan *serverModel) {
	add := func(op string, err error) {
		s, d := apiErrorDiagnostic(op, "faastic_server", err)
		diags.AddError(s, d)
	}
	changedBool := func(p, s types.Bool) bool {
		return !p.IsNull() && !p.IsUnknown() && (st == nil || s.IsNull() || p.ValueBool() != s.ValueBool())
	}
	if st != nil && !plan.SSHKeys.IsNull() && !plan.SSHKeys.IsUnknown() && !plan.SSHKeys.Equal(st.SSHKeys) {
		var keys []string
		plan.SSHKeys.ElementsAs(ctx, &keys, false)
		if err := r.pd.client.SetSSHKeys(ctx, id, keys); err != nil {
			add("set SSH keys of server "+id, err)
			return
		}
	}
	if !plan.Labels.IsNull() && !plan.Labels.IsUnknown() && (st == nil || !plan.Labels.Equal(st.Labels)) {
		labels, d := stringsFromMap(ctx, plan.Labels)
		if d.HasError() {
			diags.AddError("Invalid labels", errFromDiags(d).Error())
			return
		}
		if err := r.pd.client.SetLabels(ctx, id, labels); err != nil {
			add("set labels of server "+id, err)
			return
		}
	}
	var stDel, stReb types.Bool
	if st != nil {
		stDel, stReb = st.DeleteProtection, st.RebuildProtection
	}
	if changedBool(plan.DeleteProtection, stDel) || changedBool(plan.RebuildProtection, stReb) {
		p := client.ServiceProtection{Delete: plan.DeleteProtection.ValueBool(), Rebuild: plan.RebuildProtection.ValueBool()}
		if plan.DeleteProtection.IsNull() || plan.DeleteProtection.IsUnknown() {
			p.Delete = stDel.ValueBool()
		}
		if plan.RebuildProtection.IsNull() || plan.RebuildProtection.IsUnknown() {
			p.Rebuild = stReb.ValueBool()
		}
		if _, err := r.pd.client.SetProtection(ctx, id, p); err != nil {
			add("set protection of server "+id, err)
			return
		}
	}
	var stIPv6 types.Bool
	if st != nil {
		stIPv6 = st.IPv6
	}
	if changedBool(plan.IPv6, stIPv6) && (st != nil || plan.IPv6.ValueBool()) {
		var err error
		if plan.IPv6.ValueBool() {
			_, err = r.pd.client.EnableIPv6(ctx, id)
		} else {
			err = r.pd.client.DisableIPv6(ctx, id)
		}
		if err != nil {
			add("switch IPv6 of server "+id, err)
			return
		}
	}
	if !plan.ReverseDNS.IsNull() && (st == nil || normalizePTR(plan.ReverseDNS.ValueString()) != normalizePTR(st.ReverseDNS.ValueString())) {
		if err := r.pd.client.RequestReverseDNS(ctx, id, plan.ReverseDNS.ValueString()); err != nil {
			add("request reverse DNS of server "+id, err)
			return
		}
	}
	want := plan.PowerState.ValueString()
	cur := "running"
	if st != nil {
		cur = st.PowerState.ValueString()
	}
	if want != "" && want != cur {
		action := map[string]string{"running": "start", "stopped": "stop"}[want]
		if err := r.pd.client.Power(ctx, id, action); err != nil {
			add(action+" server "+id, err)
			return
		}
		err := r.pd.client.Poll(ctx, client.PollOptions{Interval: r.pd.pollInterval, What: "server " + id + " to be " + want},
			func(ctx context.Context) (bool, string, error) {
				vs, err := r.pd.client.GetVMStatus(ctx, id)
				if err != nil {
					return false, "", err
				}
				return vs.Status == want, vs.Status, nil
			})
		if err != nil {
			add("wait for server "+id+" to be "+want, err)
		}
	}
}

// read fills m from the API; it reports gone by setting m.ID to null.
func (r *serverResource) read(ctx context.Context, diags interface{ AddError(string, string) }, m *serverModel) {
	add := func(op string, err error) {
		s, d := apiErrorDiagnostic(op, "faastic_server", err)
		diags.AddError(s, d)
	}
	id := m.ID.ValueString()
	svc, err := r.pd.client.GetService(ctx, id)
	if client.IsNotFound(err) || (err == nil && (svc.Status == "terminated" || svc.Status == "cancelled")) {
		m.ID = types.StringNull()
		return
	}
	if err != nil {
		add("read server "+id, err)
		return
	}
	if svc.Type != "vps" {
		diags.AddError("Not a server", fmt.Sprintf("Service %s is a %s, not a server.", id, svc.Type))
		return
	}
	sub, err := r.pd.client.SubscriptionOf(ctx, id)
	if err != nil {
		add("read the subscription of server "+id, err)
		return
	}
	m.ID = types.StringValue(strings.ToLower(svc.ID))
	m.ProjectID = types.StringValue(strings.ToLower(svc.Project.ID))
	m.ProductID = types.StringValue(strings.ToLower(svc.ProductID))
	if m.Product.IsNull() || m.Product.IsUnknown() {
		m.Product = types.StringValue(strings.ToLower(svc.ProductID))
	}
	m.Name = types.StringValue(firstNonEmpty(svc.Name, svc.Label))
	m.Status = types.StringValue(svc.Status)
	m.Billing = readBilling(m.Billing, svc, sub)
	m.Labels = stringMapValue(svc.Labels)
	m.DeleteProtection = types.BoolValue(svc.Protection.Delete)
	m.RebuildProtection = types.BoolValue(svc.Protection.Rebuild)
	m.PaidThrough, m.CancelAtPeriodEnd = types.StringNull(), types.BoolNull()
	if sub != nil && billingOf(svc, sub) == billingSubscription {
		m.PaidThrough = stringOrNull(firstNonEmpty(sub.PaidThrough, svc.PaidThrough))
		m.CancelAtPeriodEnd = types.BoolValue(sub.CancelAtPeriodEnd)
	}
	if svc.Status != "active" {
		// Suspended or still pending: the VM routes answer for an active server only.
		for _, v := range []*types.String{&m.IPv4Address, &m.IPv6Address, &m.CurrentPTR} {
			if v.IsUnknown() {
				*v = types.StringNull()
			}
		}
		if m.IPv6.IsUnknown() {
			m.IPv6 = types.BoolNull()
		}
		if m.SSHKeys.IsUnknown() {
			m.SSHKeys = types.ListNull(types.StringType)
		}
		return
	}
	vs, err := r.pd.client.GetVMStatus(ctx, id)
	if err != nil {
		add("read the power state of server "+id, err)
		return
	}
	if vs.Status == "running" || vs.Status == "stopped" {
		m.PowerState = types.StringValue(vs.Status)
	}
	v6, err := r.pd.client.GetIPv6(ctx, id)
	if err != nil {
		add("read IPv6 of server "+id, err)
		return
	}
	m.IPv6, m.IPv6Address = types.BoolValue(v6.Enabled), stringOrNull(v6.Address)
	nw, err := r.pd.client.GetServerNetwork(ctx, id)
	if err != nil {
		add("read the network of server "+id, err)
		return
	}
	m.IPv4Address, m.CurrentPTR = stringOrNull(nw.Address), stringOrNull(nw.PTR)
	// reverse_dns follows the recorded request: the same name in another spelling (case, trailing dot) is no
	// change; a different recorded name (asked in the portal) shows as drift.
	if !m.ReverseDNS.IsNull() && !m.ReverseDNS.IsUnknown() && nw.PTR != "" && normalizePTR(m.ReverseDNS.ValueString()) != nw.PTR {
		m.ReverseDNS = types.StringValue(nw.PTR)
	}
	login, err := r.pd.client.GetSSHKeys(ctx, id)
	if err != nil {
		add("read SSH keys of server "+id, err)
		return
	}
	keys := login.Keys()
	if !m.SSHKeys.IsNull() && !m.SSHKeys.IsUnknown() {
		var cfg []string
		m.SSHKeys.ElementsAs(ctx, &cfg, false)
		if sameKeys(cfg, keys) {
			keys = cfg // keep the configured order and spelling
		}
	}
	if len(keys) == 0 {
		m.SSHKeys = types.ListNull(types.StringType)
	} else {
		m.SSHKeys = stringListValue(keys)
	}
}

func sameKeys(a, b []string) bool {
	norm := func(in []string) []string {
		out := make([]string, 0, len(in))
		for _, k := range in {
			out = append(out, strings.Join(strings.Fields(k), " "))
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(norm(a), norm(b))
}

func (r *serverResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st serverModel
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

func (r *serverResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st serverModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := st.ID.ValueString()
	unlock := r.pd.locks.Lock("service:" + id)
	defer unlock()
	if !plan.Name.IsUnknown() && plan.Name.ValueString() != st.Name.ValueString() {
		if renameService(ctx, r.pd, &resp.Diagnostics, "server", "faastic_server", id, plan.Name.ValueString()); resp.Diagnostics.HasError() {
			return
		}
	}
	if !plan.ProductID.IsUnknown() && !strings.EqualFold(plan.ProductID.ValueString(), st.ProductID.ValueString()) {
		if changeServicePlan(ctx, r.pd, &resp.Diagnostics, "server", "faastic_server", "vps", id, plan.Product.ValueString()); resp.Diagnostics.HasError() {
			return
		}
	}
	r.applyDay2(ctx, &resp.Diagnostics, id, &st, &plan)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = st.ID
	r.read(ctx, &resp.Diagnostics, &plan)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.ID.IsNull() {
		resp.Diagnostics.AddError("Server gone", "Server "+id+" disappeared while it was being changed.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *serverResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st serverModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if st.Billing.ValueString() == billingSubscription {
		refuseSubscriptionDestroy(&resp.Diagnostics, "Server", st.Name.ValueString(), st.PaidThrough.ValueString(), false)
		return
	}
	if st.DeleteProtection.ValueBool() {
		resp.Diagnostics.AddError("Delete protection is on",
			"Server "+st.Name.ValueString()+" has delete_protection = true. Set it to false and apply, then destroy.")
		return
	}
	terminate(ctx, &resp.Diagnostics, r.pd, "server", st.ID.ValueString())
}

func (r *serverResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := parseImportID("faastic_server", req.ID, 1)
	if err != nil {
		addImportIDError(&resp.Diagnostics, "faastic_server", req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("power_state"), "running")...)
}

// normalizePTR is the platform's spelling of a PTR name: lowercase, no trailing dot.
func normalizePTR(s string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
}
