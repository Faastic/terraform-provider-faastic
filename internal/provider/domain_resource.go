// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() { registerResource(NewDomainResource) }

var (
	_ resource.Resource                     = (*domainResource)(nil)
	_ resource.ResourceWithConfigure        = (*domainResource)(nil)
	_ resource.ResourceWithImportState      = (*domainResource)(nil)
	_ resource.ResourceWithModifyPlan       = (*domainResource)(nil)
	_ resource.ResourceWithConfigValidators = (*domainResource)(nil)
)

// NewDomainResource returns the faastic_domain resource.
func NewDomainResource() resource.Resource { return &domainResource{} }

type domainResource struct{ pd *providerData }

type domainModel struct {
	ID                  types.String `tfsdk:"id"`
	Name                types.String `tfsdk:"name"`
	ProjectID           types.String `tfsdk:"project_id"`
	Billing             types.String `tfsdk:"billing"`
	AcceptTerms         types.Bool   `tfsdk:"accept_terms"`
	Years               types.Int64  `tfsdk:"years"`
	AuthCode            types.String `tfsdk:"auth_code"`
	RegistrantContactID types.String `tfsdk:"registrant_contact_id"`
	AdminContactID      types.String `tfsdk:"admin_contact_id"`
	TechContactID       types.String `tfsdk:"tech_contact_id"`
	BillingContactID    types.String `tfsdk:"billing_contact_id"`
	Nameservers         types.List   `tfsdk:"nameservers"`
	UseFaasticDNS       types.Bool   `tfsdk:"use_faastic_dns"`
	TransferLock        types.Bool   `tfsdk:"transfer_lock"`
	AutoRenew           types.Bool   `tfsdk:"auto_renew"`
	Status              types.String `tfsdk:"status"`
	ExpiresAt           types.String `tfsdk:"expires_at"`
	PaidThrough         types.String `tfsdk:"paid_through"`
	CancelAtPeriodEnd   types.Bool   `tfsdk:"cancel_at_period_end"`
}

func (r *domainResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_domain"
}

func (r *domainResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	contact := func(role string) schema.StringAttribute {
		return schema.StringAttribute{
			Optional: true, MarkdownDescription: "Saved `faastic_domain_contact` for the " + role + " role. A change updates the registry. " +
				"Terraform cannot read which saved contact the registry holds, so a change made in the portal is not detected.",
			Validators: []validator.String{uuidValidator()},
		}
	}
	a := map[string]schema.Attribute{
		"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Service UUID.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		"name": schema.StringAttribute{
			Required: true, MarkdownDescription: "The domain, lower case, e.g. `example.be`.",
			Validators:    []validator.String{stringvalidator.RegexMatches(zoneNameRe, "must be a lower-case domain name without trailing dot")},
			PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
		},
		"project_id": schema.StringAttribute{
			Optional: true, Computed: true, MarkdownDescription: "Project UUID. Default: the default project. Fixed after create.",
			Validators:    []validator.String{uuidValidator()},
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), replaceUnlessImported()},
		},
		"billing":      billingAttribute(),
		"accept_terms": acceptTermsAttribute(),
		"years": schema.Int64Attribute{
			Optional: true, MarkdownDescription: "Registration term in years, 1-10 (default 1). Only used to register.",
			Validators: []validator.Int64{int64validator.Between(1, 10)},
		},
		"auth_code": schema.StringAttribute{
			Optional: true, Sensitive: true,
			MarkdownDescription: "Transfer the domain in with this EPP code instead of registering it. Only used to create.",
		},
		"registrant_contact_id": schema.StringAttribute{
			Optional: true, MarkdownDescription: "Saved `faastic_domain_contact` that owns the domain. Only used to create: " +
				"changing the owner needs the portal (re-authentication of the organization owner).",
			Validators: []validator.String{uuidValidator()},
		},
		"admin_contact_id":   contact("admin"),
		"tech_contact_id":    contact("tech"),
		"billing_contact_id": contact("billing"),
		"nameservers": schema.ListAttribute{
			Optional: true, Computed: true, ElementType: types.StringType,
			MarkdownDescription: "Nameservers, at least two. Unset: not managed (a new domain gets Faastic's).",
			Validators:          []validator.List{listvalidator.SizeAtLeast(2), listvalidator.ValueStringsAre(stringvalidator.RegexMatches(zoneNameRe, "must be a lower-case host name"))},
			PlanModifiers:       []planmodifier.List{listplanmodifier.UseStateForUnknown()},
		},
		"use_faastic_dns": schema.BoolAttribute{
			Optional: true, MarkdownDescription: "Create the domain's DNS zone at Faastic and point the nameservers there " +
				"(then manage records with `faastic_dns_record`). Conflicts with `nameservers`.",
		},
		"transfer_lock": schema.BoolAttribute{
			Optional: true, Computed: true, MarkdownDescription: "Registrar transfer lock. Unset: not managed.",
			PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		},
		"auto_renew": schema.BoolAttribute{
			Optional: true, Computed: true,
			MarkdownDescription: "`subscription` domains: charge the saved card at renewal. A `credit` domain renews from credit; " +
				"leave this unset for it. Unset: not managed.",
			PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		},
		"status":     schema.StringAttribute{Computed: true, MarkdownDescription: "Service status."},
		"expires_at": schema.StringAttribute{Computed: true, MarkdownDescription: "Registry expiry (RFC 3339)."},
	}
	billingTimeAttributes(a)
	resp.Schema = schema.Schema{
		MarkdownDescription: "A domain name.\n\n" +
			"**Create** registers it (or transfers it in with `auth_code`) on prepaid credit or post-pay, with " +
			"`accept_terms = true`; the registration price is deducted at once.\n\n" +
			"**Import** works for every domain of the organization.\n\n" +
			"**Destroy never deletes a domain at the registry.** A `credit` or `postpaid` domain is removed from the " +
			"state with a warning and keeps renewing until cancelled in the portal. Destroying a `subscription` domain " +
			"is refused (it would cancel it): stop managing it with a `removed` block (`lifecycle { destroy = false }`).",
		Attributes: a,
	}
}

func (r *domainResource) ConfigValidators(context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{resourcevalidator.Conflicting(path.MatchRoot("nameservers"), path.MatchRoot("use_faastic_dns"))}
}

func (r *domainResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *domainResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() { // destroy
		// A subscription domain is never removed by Terraform: switching its auto-renew off would cancel it.
		// Use a removed block (lifecycle { destroy = false }) to stop managing it. Credit and post-pay domains
		// are forgotten with a warning (the registry deletes nothing).
		var st domainModel
		resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
		if st.Billing.ValueString() == billingSubscription {
			refuseSubscriptionDestroy(&resp.Diagnostics, "Domain", st.Name.ValueString(), st.PaidThrough.ValueString(), false)
		}
		return
	}
	var plan, st domainModel
	var cfgAutoRenew types.Bool
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("auto_renew"), &cfgAutoRenew)...)
	if req.State.Raw.IsNull() {
		checkCreateBilling(&resp.Diagnostics, plan.Billing, plan.AcceptTerms)
		if plan.Billing.ValueString() != billingSubscription && !cfgAutoRenew.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("auto_renew"), "auto_renew is for subscription domains",
				"A domain on credit or post-pay renews from it. Leave auto_renew unset.")
		}
		return
	}
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Billing.IsUnknown() && plan.Billing.ValueString() != st.Billing.ValueString() {
		resp.Diagnostics.AddAttributeError(path.Root("billing"), "Billing cannot be switched yet",
			fmt.Sprintf("This domain is billed as %q (platform PLAN P9); set billing = %q.", st.Billing.ValueString(), st.Billing.ValueString()))
	}
	if !st.RegistrantContactID.IsNull() && !plan.RegistrantContactID.Equal(st.RegistrantContactID) {
		resp.Diagnostics.AddAttributeError(path.Root("registrant_contact_id"), "Owner changes need the portal",
			"Changing a domain's owner needs the organization owner to re-authenticate in the portal; an API token cannot do it.")
	}
	if st.Billing.ValueString() != billingSubscription && !cfgAutoRenew.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("auto_renew"), "auto_renew is for subscription domains",
			"A domain on "+st.Billing.ValueString()+" renews from "+st.Billing.ValueString()+". Leave auto_renew unset.")
	}
	if len(resp.RequiresReplace) > 0 {
		resp.Diagnostics.AddWarning("Replacing a domain keeps the old one",
			"Destroying "+st.Name.ValueString()+" only removes it from the state; it stays registered in the organization.")
	}
}

func (r *domainResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan domainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()
	in := client.DomainOrderInput{
		AcceptTerms: true, PayWith: plan.Billing.ValueString(), Domain: plan.Name.ValueString(), Action: "register",
		Years: int64Or(plan.Years, 0), ProjectID: stringOr(plan.ProjectID, ""), ContactID: stringOr(plan.RegistrantContactID, ""),
	}
	if !plan.AuthCode.IsNull() {
		in.Action, in.AuthCode, in.Years = "transfer", plan.AuthCode.ValueString(), 0
	}
	order, err := r.pd.client.OrderDomain(ctx, client.NewIdempotencyKey(), in)
	if err != nil {
		addOrderError(&resp.Diagnostics, "domain "+in.Domain, "faastic_domain", err)
		return
	}
	plan.ID = types.StringValue(strings.ToLower(order.Service.ID))
	saveNulls := func() {
		m := plan
		for _, v := range []*types.String{&m.ProjectID, &m.Status, &m.ExpiresAt, &m.PaidThrough} {
			if v.IsUnknown() {
				*v = types.StringNull()
			}
		}
		for _, v := range []*types.Bool{&m.TransferLock, &m.AutoRenew, &m.CancelAtPeriodEnd} {
			if v.IsUnknown() {
				*v = types.BoolNull()
			}
		}
		if m.Nameservers.IsUnknown() {
			m.Nameservers = types.ListNull(types.StringType)
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
	}
	if err := waitProvisioned(ctx, r.pd, plan.ID.ValueString()); err != nil {
		saveNulls()
		addAPIError(&resp.Diagnostics, "wait for domain "+in.Domain, "faastic_domain", err)
		return
	}
	if r.apply(ctx, &resp.Diagnostics, nil, &plan); resp.Diagnostics.HasError() {
		saveNulls()
		return
	}
	if r.read(ctx, &resp.Diagnostics, &plan); resp.Diagnostics.HasError() {
		saveNulls()
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// apply brings nameservers, lock, auto-renew and contacts to the plan; st
// is nil right after create.
func (r *domainResource) apply(ctx context.Context, diags *diag.Diagnostics, st, plan *domainModel) {
	id := plan.ID.ValueString()
	add := func(op string, err error) {
		addAPIError(diags, op+" of domain "+plan.Name.ValueString(), "faastic_domain", err)
	}
	if plan.UseFaasticDNS.ValueBool() && (st == nil || !st.UseFaasticDNS.ValueBool()) {
		if err := r.pd.client.SetupFaasticDNS(ctx, id); err != nil {
			add("set up Faastic DNS", err)
			return
		}
	}
	if !plan.Nameservers.IsNull() && !plan.Nameservers.IsUnknown() && (st == nil || !plan.Nameservers.Equal(st.Nameservers)) {
		var ns []string
		plan.Nameservers.ElementsAs(ctx, &ns, false)
		if err := r.pd.client.SetNameservers(ctx, id, ns); err != nil {
			add("set nameservers", err)
			return
		}
	}
	if !plan.TransferLock.IsNull() && !plan.TransferLock.IsUnknown() && (st == nil || !plan.TransferLock.Equal(st.TransferLock)) {
		if err := r.pd.client.SetDomainLock(ctx, id, plan.TransferLock.ValueBool()); err != nil {
			add("set the transfer lock", err)
			return
		}
	}
	if !plan.AutoRenew.IsNull() && !plan.AutoRenew.IsUnknown() && (st == nil || !plan.AutoRenew.Equal(st.AutoRenew)) {
		if err := r.pd.client.SetAutoRenew(ctx, id, plan.AutoRenew.ValueBool()); err != nil {
			add("set auto-renew", err)
			return
		}
	}
	for role, v := range map[string][2]types.String{
		"admin":   {plan.AdminContactID, stOr(st, func(m *domainModel) types.String { return m.AdminContactID })},
		"tech":    {plan.TechContactID, stOr(st, func(m *domainModel) types.String { return m.TechContactID })},
		"billing": {plan.BillingContactID, stOr(st, func(m *domainModel) types.String { return m.BillingContactID })},
	} {
		if !v[0].IsNull() && !v[0].IsUnknown() && !strings.EqualFold(v[0].ValueString(), v[1].ValueString()) {
			if err := r.pd.client.SetDomainContact(ctx, id, []string{role}, v[0].ValueString()); err != nil {
				add("set the "+role+" contact", err)
				return
			}
		}
	}
}

func stOr(st *domainModel, f func(*domainModel) types.String) types.String {
	if st == nil {
		return types.StringNull()
	}
	return f(st)
}

// read fills m from the API; it reports gone by setting m.ID to null.
func (r *domainResource) read(ctx context.Context, diags *diag.Diagnostics, m *domainModel) {
	id := m.ID.ValueString()
	svc, err := r.pd.client.GetService(ctx, id)
	if client.IsNotFound(err) || (err == nil && (svc.Status == "terminated" || svc.Status == "cancelled")) {
		m.ID = types.StringNull()
		return
	}
	if err != nil {
		addAPIError(diags, "read domain "+id, "faastic_domain", err)
		return
	}
	if svc.Type != "domain" {
		diags.AddError("Not a domain", fmt.Sprintf("Service %s is a %s, not a domain.", id, svc.Type))
		return
	}
	d, err := r.pd.client.GetDomain(ctx, id)
	if err != nil {
		addAPIError(diags, "read domain "+id, "faastic_domain", err)
		return
	}
	sub, err := r.pd.client.SubscriptionOf(ctx, id)
	if err != nil {
		addAPIError(diags, "read the subscription of domain "+id, "faastic_domain", err)
		return
	}
	m.ID = types.StringValue(strings.ToLower(svc.ID))
	m.Name = types.StringValue(strings.ToLower(d.Domain))
	m.ProjectID = types.StringValue(strings.ToLower(svc.Project.ID))
	m.Billing = readBilling(m.Billing, svc, sub)
	m.Status = types.StringValue(svc.Status)
	m.ExpiresAt = stringOrNull(d.ExpiresAt)
	m.AutoRenew = types.BoolValue(d.AutoRenew)
	if d.Info != nil {
		ns := make([]string, 0, len(d.Info.NameServers))
		for _, n := range d.Info.NameServers {
			ns = append(ns, strings.TrimSuffix(strings.ToLower(n), "."))
		}
		m.Nameservers = stringListValue(ns)
		if d.Info.Locked != nil {
			m.TransferLock = types.BoolValue(*d.Info.Locked)
		}
	}
	if m.Nameservers.IsUnknown() {
		m.Nameservers = types.ListNull(types.StringType)
	}
	if m.TransferLock.IsUnknown() {
		m.TransferLock = types.BoolNull()
	}
	m.PaidThrough, m.CancelAtPeriodEnd = types.StringNull(), types.BoolNull()
	if sub != nil && billingOf(svc, sub) == billingSubscription {
		m.PaidThrough = stringOrNull(firstNonEmpty(sub.PaidThrough, svc.PaidThrough))
		m.CancelAtPeriodEnd = types.BoolValue(sub.CancelAtPeriodEnd)
	}
}

func (r *domainResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st domainModel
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

func (r *domainResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st domainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = st.ID
	unlock := r.pd.locks.Lock("service:" + st.ID.ValueString())
	defer unlock()
	if r.apply(ctx, &resp.Diagnostics, &st, &plan); resp.Diagnostics.HasError() {
		return
	}
	if r.read(ctx, &resp.Diagnostics, &plan); resp.Diagnostics.HasError() {
		return
	}
	if plan.ID.IsNull() {
		resp.Diagnostics.AddError("Domain gone", "Domain "+st.Name.ValueString()+" disappeared while it was being changed.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *domainResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st domainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	expiry := st.ExpiresAt.ValueString()
	if expiry == "" {
		expiry = "its expiry date"
	}
	if st.Billing.ValueString() == billingSubscription {
		// Refused at plan time; never cancel (auto-renew off) a subscription domain from Terraform.
		refuseSubscriptionDestroy(&resp.Diagnostics, "Domain", st.Name.ValueString(), st.PaidThrough.ValueString(), false)
		return
	}
	// The renewal of a credit or post-pay domain is the platform's (credit design step 5);
	// switching its auto-renew would turn it into an invoiced subscription.
	resp.Diagnostics.AddWarning("Domain kept at the registry",
		fmt.Sprintf("%s is removed from the Terraform state but stays registered until %s, and renews from %s unless you "+
			"cancel it in the portal.", st.Name.ValueString(), expiry, st.Billing.ValueString()))
}

func (r *domainResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := parseImportID("faastic_domain", req.ID, 1)
	if err != nil {
		addImportIDError(&resp.Diagnostics, "faastic_domain", req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
}
