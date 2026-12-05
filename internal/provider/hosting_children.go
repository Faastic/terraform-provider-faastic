// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

type diagnostics = diag.Diagnostics

func init() {
	registerResource(func() resource.Resource { return &hostingWebsiteResource{} })
	registerResource(func() resource.Resource { return &hostingMailDomainResource{} })
	registerResource(func() resource.Resource { return &hostingMailboxResource{} })
	registerResource(func() resource.Resource { return &hostingDatabaseResource{} })
	registerResource(func() resource.Resource { return &hostingCronJobResource{} })
}

// hostingChild is the shared part of the resources inside a hosting account.
type hostingChild struct{ pd *providerData }

func (h *hostingChild) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	h.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

var (
	replaceS = []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keepS    = []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	keepB    = []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}
)

func hostingIDAttribute() schema.StringAttribute {
	return schema.StringAttribute{Required: true, MarkdownDescription: "Id of the `faastic_hosting` account. Changing it replaces this.",
		Validators: []validator.String{uuidValidator()}, PlanModifiers: replaceS}
}

// isHostingGone is a 404, or an account that has been deleted.
func isHostingGone(err error) bool {
	if client.IsNotFound(err) {
		return true
	}
	ae, ok := client.AsAPIError(err)
	return ok && (strings.Contains(ae.Message, "has been deleted") || strings.Contains(ae.Message, "not a hosting account"))
}

func setStrings(ctx context.Context, diags *diag.Diagnostics, s types.Set) []string {
	if s.IsNull() || s.IsUnknown() {
		return nil
	}
	var out []string
	diags.Append(s.ElementsAs(ctx, &out, false)...)
	return out
}

// syncStringSet adds what want has and have lacks, then removes the rest.
func syncStringSet(have, want []string, add, del func(string) error) error {
	for _, w := range want {
		if !slices.Contains(have, w) {
			if err := add(w); err != nil {
				return err
			}
		}
	}
	for _, h := range have {
		if !slices.Contains(want, h) {
			if err := del(h); err != nil {
				return err
			}
		}
	}
	return nil
}

func importParts(ctx context.Context, resp *resource.ImportStateResponse, typ, id string, attrs ...string) {
	// The first part is the hosting account's UUID; the rest are names.
	parts := strings.Split(strings.TrimSpace(id), "/")
	var err error
	switch {
	case len(parts) != len(attrs):
		err = fmt.Errorf("expected %d parts separated by /, got %d", len(attrs), len(parts))
	case !client.IsUUID(parts[0]):
		err = fmt.Errorf("part 1 (%q) is not a UUID", parts[0])
	case slices.Contains(parts, ""):
		err = fmt.Errorf("a part is empty")
	}
	if err != nil {
		addImportIDError(&resp.Diagnostics, typ, id, err)
		return
	}
	parts[0] = strings.ToLower(parts[0])
	for i, a := range attrs {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(a), parts[i])...)
	}
}

/* ───────────── faastic_hosting_website ───────────── */

type hostingWebsiteResource struct{ hostingChild }

type hostingWebsiteModel struct {
	HostingID     types.String `tfsdk:"hosting_id"`
	Domain        types.String `tfsdk:"domain"`
	Aliases       types.Set    `tfsdk:"aliases"`
	PHPVersion    types.String `tfsdk:"php_version"`
	ProxyTemplate types.String `tfsdk:"proxy_template"`
	LetsEncrypt   types.Bool   `tfsdk:"lets_encrypt"`
	ForceSSL      types.Bool   `tfsdk:"force_ssl"`
	HSTS          types.Bool   `tfsdk:"hsts"`
	IPAddress     types.String `tfsdk:"ip_address"`
	DocumentRoot  types.String `tfsdk:"document_root"`
}

func (r *hostingWebsiteResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_hosting_website"
}

func (r *hostingWebsiteResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A website in a `faastic_hosting` account. Free (within the plan's limits). The account's main domain " +
			"already has a website: import it (`<hosting_uuid>/<domain>`) instead of creating it. Destroy deletes the site's files, logs and certificate.",
		Attributes: map[string]schema.Attribute{
			"hosting_id": hostingIDAttribute(),
			"domain": schema.StringAttribute{Required: true, PlanModifiers: replaceS, MarkdownDescription: "Domain or subdomain, e.g. `shop.example.com`.",
				Validators: []validator.String{stringvalidator.LengthBetween(3, 253), noSurroundingSpace()}},
			"aliases": schema.SetAttribute{Optional: true, Computed: true, ElementType: types.StringType,
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "Extra host names served by the site. `www.<domain>` is added by the server and not listed. Unset: not managed."},
			"php_version": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepS,
				MarkdownDescription: "PHP version, e.g. `8.3`. Unset: the server's default."},
			"proxy_template": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepS,
				MarkdownDescription: "nginx proxy template, e.g. `default` or `caching`. Unset: not managed."},
			"lets_encrypt": schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: keepB,
				MarkdownDescription: "A Let's Encrypt certificate (the domain must point at the account). Unset: not managed."},
			"force_ssl":     schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: keepB, MarkdownDescription: "Redirect http:// to https://."},
			"hsts":          schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: keepB, MarkdownDescription: "Send Strict-Transport-Security."},
			"ip_address":    schema.StringAttribute{Computed: true, PlanModifiers: keepS, MarkdownDescription: "The address to point the domain at."},
			"document_root": schema.StringAttribute{Computed: true, PlanModifiers: keepS, MarkdownDescription: "Path of the site's files on the server."},
		},
	}
}

func (r *hostingWebsiteResource) apply(ctx context.Context, diags *diag.Diagnostics, st, plan *hostingWebsiteModel) {
	hid, dom := plan.HostingID.ValueString(), plan.Domain.ValueString()
	cur, err := r.pd.client.GetHostingWebsite(ctx, hid, dom)
	if err != nil {
		addAPIError(diags, "read website "+dom, "faastic_hosting_website", err)
		return
	}
	patch := map[string]any{}
	if v := knownString(plan.PHPVersion); v != "" && (cur.PHP == nil || *cur.PHP != v) {
		patch["php"] = v
	}
	if v := knownString(plan.ProxyTemplate); v != "" && v != cur.ProxyTemplate {
		patch["proxyTemplate"] = v
	}
	if want := setStrings(ctx, diags, plan.Aliases); !plan.Aliases.IsNull() && !plan.Aliases.IsUnknown() {
		err := syncStringSet(extraAliases(cur), want,
			func(a string) error { return r.pd.client.AddHostingWebsiteAlias(ctx, hid, dom, a) },
			func(a string) error { return r.pd.client.DeleteHostingWebsiteAlias(ctx, hid, dom, a) })
		if err != nil {
			addAPIError(diags, "set the aliases of "+dom, "faastic_hosting_website", err)
			return
		}
	}
	if v := knownBool(plan.LetsEncrypt); v != nil && *v != cur.SSL.LetsEncrypt {
		if err := r.pd.client.SetHostingWebsiteLetsEncrypt(ctx, hid, dom, *v); err != nil {
			addAPIError(diags, "set the certificate of "+dom, "faastic_hosting_website", err)
			return
		}
	}
	if v := knownBool(plan.ForceSSL); v != nil && *v != cur.SSL.Force {
		patch["forceSsl"] = *v
	}
	if v := knownBool(plan.HSTS); v != nil && *v != cur.SSL.HSTS {
		patch["hsts"] = *v
	}
	if len(patch) > 0 {
		if err := r.pd.client.PatchHostingWebsite(ctx, hid, dom, patch); err != nil {
			addAPIError(diags, "change website "+dom, "faastic_hosting_website", err)
		}
	}
}

func extraAliases(w *client.HostingWebsite) []string {
	out := []string{}
	for _, a := range w.Aliases {
		if a != "www."+w.Domain {
			out = append(out, a)
		}
	}
	return out
}

// read fills m; it returns false when the website is gone.
func (r *hostingWebsiteResource) read(ctx context.Context, diags *diag.Diagnostics, m *hostingWebsiteModel) bool {
	w, err := r.pd.client.GetHostingWebsite(ctx, m.HostingID.ValueString(), m.Domain.ValueString())
	if isHostingGone(err) {
		return false
	}
	if err != nil {
		addAPIError(diags, "read website "+m.Domain.ValueString(), "faastic_hosting_website", err)
		return true
	}
	m.Domain, m.Aliases = types.StringValue(w.Domain), stringSetValue(extraAliases(w))
	m.PHPVersion = types.StringNull()
	if w.PHP != nil {
		m.PHPVersion = types.StringValue(*w.PHP)
	}
	m.ProxyTemplate, m.LetsEncrypt = types.StringValue(w.ProxyTemplate), types.BoolValue(w.SSL.LetsEncrypt)
	m.ForceSSL, m.HSTS = types.BoolValue(w.SSL.Force), types.BoolValue(w.SSL.HSTS)
	m.IPAddress, m.DocumentRoot = stringOrNull(w.IP), stringOrNull(w.DocumentRoot)
	return true
}

func (r *hostingWebsiteResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan hostingWebsiteModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	hid, dom := plan.HostingID.ValueString(), strings.ToLower(plan.Domain.ValueString())
	if _, err := r.pd.client.AddHostingWebsite(ctx, hid, dom, setStrings(ctx, &resp.Diagnostics, plan.Aliases), knownString(plan.PHPVersion)); err != nil {
		addAPIError(&resp.Diagnostics, "add website "+dom, "faastic_hosting_website", err)
		return
	}
	plan.Domain = types.StringValue(dom)
	r.apply(ctx, &resp.Diagnostics, nil, &plan)
	r.read(ctx, &resp.Diagnostics, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *hostingWebsiteResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st hostingWebsiteModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.read(ctx, &resp.Diagnostics, &st) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

func (r *hostingWebsiteResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st hostingWebsiteModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.apply(ctx, &resp.Diagnostics, &st, &plan); resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &resp.Diagnostics, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *hostingWebsiteResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st hostingWebsiteModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if err := r.pd.client.DeleteHostingWebsite(ctx, st.HostingID.ValueString(), st.Domain.ValueString()); err != nil && !isHostingGone(err) {
		addAPIError(&resp.Diagnostics, "delete website "+st.Domain.ValueString(), "faastic_hosting_website", err)
	}
}

func (r *hostingWebsiteResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importParts(ctx, resp, "faastic_hosting_website", req.ID, "hosting_id", "domain")
}

/* ───────────── faastic_hosting_mail_domain ───────────── */

type hostingMailDomainResource struct{ hostingChild }

type hostingMailDomainModel struct {
	HostingID  types.String `tfsdk:"hosting_id"`
	Domain     types.String `tfsdk:"domain"`
	Antispam   types.Bool   `tfsdk:"antispam"`
	Antivirus  types.Bool   `tfsdk:"antivirus"`
	DKIM       types.Bool   `tfsdk:"dkim"`
	RejectSpam types.Bool   `tfsdk:"reject_spam"`
	Catchall   types.String `tfsdk:"catchall"`
	RateLimit  types.Int64  `tfsdk:"rate_limit"`
	DNSRecords types.List   `tfsdk:"dns_records"`
}

var dnsHintType = types.ObjectType{AttrTypes: map[string]attr.Type{"name": types.StringType, "type": types.StringType, "value": types.StringType}}

func (r *hostingMailDomainResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_hosting_mail_domain"
}

func (r *hostingMailDomainResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	b := func(d string) schema.BoolAttribute {
		return schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: keepB, MarkdownDescription: d + " Unset: not managed."}
	}
	c := func(d string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: d}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A mail domain in a `faastic_hosting` account. The account's main domain already has one: import it " +
			"(`<hosting_uuid>/<domain>`). `dns_records` lists what to publish (MX, SPF, DKIM, DMARC); feed them to `faastic_dns_record` " +
			"when the zone is with Faastic. Destroy deletes the domain with all its mailboxes and mail.",
		Attributes: map[string]schema.Attribute{
			"hosting_id": hostingIDAttribute(),
			"domain": schema.StringAttribute{Required: true, PlanModifiers: replaceS, MarkdownDescription: "Mail domain, e.g. `example.com`.",
				Validators: []validator.String{stringvalidator.LengthBetween(3, 253), noSurroundingSpace()}},
			"antispam": b("Spam filter."), "antivirus": b("Virus scanning."), "dkim": b("DKIM signing."), "reject_spam": b("Refuse obvious spam at the door."),
			"catchall": schema.StringAttribute{Optional: true, MarkdownDescription: "Deliver mail for unknown addresses to this address. Unset: rejected."},
			"rate_limit": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Validators: []validator.Int64{int64validator.Between(1, 10000)}, MarkdownDescription: "Most messages per hour for the domain. Unset: not managed."},
			"dns_records": schema.ListNestedAttribute{Computed: true, PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "The DNS records the domain needs.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name": c("Record name."), "type": c("`A`, `MX`, `TXT`…"), "value": c("Record value."),
				}}},
		},
	}
}

func (m *hostingMailDomainModel) flags() map[string]any {
	out := map[string]any{}
	for k, v := range map[string]types.Bool{"antispam": m.Antispam, "antivirus": m.Antivirus, "dkim": m.DKIM, "rejectSpam": m.RejectSpam} {
		if b := knownBool(v); b != nil {
			out[k] = *b
		}
	}
	return out
}

func (r *hostingMailDomainResource) apply(ctx context.Context, diags *diag.Diagnostics, plan *hostingMailDomainModel) {
	hid, dom := plan.HostingID.ValueString(), plan.Domain.ValueString()
	cur, err := r.pd.client.GetHostingMailDomain(ctx, hid, dom)
	if err != nil {
		addAPIError(diags, "read mail domain "+dom, "faastic_hosting_mail_domain", err)
		return
	}
	patch := map[string]any{}
	have := map[string]bool{"antispam": cur.Antispam, "antivirus": cur.Antivirus, "dkim": cur.DKIM, "rejectSpam": cur.RejectSpam}
	for k, v := range plan.flags() {
		if have[k] != v.(bool) {
			patch[k] = v
		}
	}
	curCatch := ""
	if cur.Catchall != nil {
		curCatch = *cur.Catchall
	}
	if want := plan.Catchall.ValueString(); want != curCatch {
		patch["catchall"] = want
	}
	if v := knownInt(plan.RateLimit); v > 0 && (cur.RateLimit == nil || *cur.RateLimit != v) {
		patch["rateLimit"] = v
	}
	if len(patch) > 0 {
		if err := r.pd.client.PatchHostingMailDomain(ctx, hid, dom, patch); err != nil {
			addAPIError(diags, "change mail domain "+dom, "faastic_hosting_mail_domain", err)
		}
	}
}

func (r *hostingMailDomainResource) read(ctx context.Context, diags *diag.Diagnostics, m *hostingMailDomainModel) bool {
	hid, dom := m.HostingID.ValueString(), m.Domain.ValueString()
	d, err := r.pd.client.GetHostingMailDomain(ctx, hid, dom)
	if isHostingGone(err) {
		return false
	}
	if err != nil {
		addAPIError(diags, "read mail domain "+dom, "faastic_hosting_mail_domain", err)
		return true
	}
	m.Domain = types.StringValue(d.Domain)
	m.Antispam, m.Antivirus, m.DKIM, m.RejectSpam = types.BoolValue(d.Antispam), types.BoolValue(d.Antivirus), types.BoolValue(d.DKIM), types.BoolValue(d.RejectSpam)
	m.Catchall = types.StringNull()
	if d.Catchall != nil && *d.Catchall != "" {
		m.Catchall = types.StringValue(*d.Catchall)
	}
	m.RateLimit = types.Int64Null()
	if d.RateLimit != nil {
		m.RateLimit = types.Int64Value(*d.RateLimit)
	}
	recs, err := r.pd.client.GetHostingMailDNS(ctx, hid, dom)
	if err != nil {
		addAPIError(diags, "read the DNS records of "+dom, "faastic_hosting_mail_domain", err)
		return true
	}
	vals := make([]attr.Value, 0, len(recs))
	for _, x := range recs {
		vals = append(vals, types.ObjectValueMust(dnsHintType.AttrTypes, map[string]attr.Value{
			"name": types.StringValue(x.Name), "type": types.StringValue(x.Type), "value": types.StringValue(x.Value)}))
	}
	m.DNSRecords = types.ListValueMust(dnsHintType, vals)
	return true
}

func (r *hostingMailDomainResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan hostingMailDomainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.Domain = types.StringValue(strings.ToLower(plan.Domain.ValueString()))
	body := plan.flags()
	delete(body, "rejectSpam")
	body["domain"] = plan.Domain.ValueString()
	if err := r.pd.client.AddHostingMailDomain(ctx, plan.HostingID.ValueString(), body); err != nil {
		addAPIError(&resp.Diagnostics, "add mail domain "+plan.Domain.ValueString(), "faastic_hosting_mail_domain", err)
		return
	}
	r.apply(ctx, &resp.Diagnostics, &plan)
	r.read(ctx, &resp.Diagnostics, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *hostingMailDomainResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st hostingMailDomainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.read(ctx, &resp.Diagnostics, &st) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

func (r *hostingMailDomainResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan hostingMailDomainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.apply(ctx, &resp.Diagnostics, &plan); resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &resp.Diagnostics, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *hostingMailDomainResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st hostingMailDomainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if err := r.pd.client.DeleteHostingMailDomain(ctx, st.HostingID.ValueString(), st.Domain.ValueString()); err != nil && !isHostingGone(err) {
		addAPIError(&resp.Diagnostics, "delete mail domain "+st.Domain.ValueString(), "faastic_hosting_mail_domain", err)
	}
}

func (r *hostingMailDomainResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importParts(ctx, resp, "faastic_hosting_mail_domain", req.ID, "hosting_id", "domain")
}

/* ───────────── faastic_hosting_mailbox ───────────── */

type hostingMailboxResource struct{ hostingChild }

type hostingMailboxModel struct {
	HostingID   types.String `tfsdk:"hosting_id"`
	Domain      types.String `tfsdk:"domain"`
	Account     types.String `tfsdk:"account"`
	Password    types.String `tfsdk:"password"`
	QuotaMB     types.Int64  `tfsdk:"quota_mb"`
	Forwards    types.Set    `tfsdk:"forwards"`
	ForwardOnly types.Bool   `tfsdk:"forward_only"`
	Autoreply   types.String `tfsdk:"autoreply"`
	Address     types.String `tfsdk:"address"`
}

func (r *hostingMailboxResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_hosting_mailbox"
}

func (r *hostingMailboxResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A mailbox on a `faastic_hosting_mail_domain`. The password is set by you and kept in the state " +
			"(sensitive); the API never returns it, so a password changed in the portal is not detected. Destroy deletes the mailbox and its mail.",
		Attributes: map[string]schema.Attribute{
			"hosting_id": hostingIDAttribute(),
			"domain":     schema.StringAttribute{Required: true, PlanModifiers: replaceS, MarkdownDescription: "The mail domain."},
			"account": schema.StringAttribute{Required: true, PlanModifiers: replaceS, MarkdownDescription: "Local part, e.g. `info`.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 64), noSurroundingSpace()}},
			"password": schema.StringAttribute{Required: true, Sensitive: true, MarkdownDescription: "Mailbox password.",
				Validators: []validator.String{stringvalidator.LengthBetween(8, 128)}},
			"quota_mb": schema.Int64Attribute{Optional: true, MarkdownDescription: "Quota in MB. Unset: unlimited (within the plan).",
				Validators: []validator.Int64{int64validator.AtLeast(1)}},
			"forwards": schema.SetAttribute{Optional: true, Computed: true, ElementType: types.StringType,
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "Addresses mail is forwarded to. Unset: not managed."},
			"forward_only": schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: keepB,
				MarkdownDescription: "Forward without keeping a copy. Unset: not managed."},
			"autoreply": schema.StringAttribute{Optional: true, MarkdownDescription: "Out-of-office text. Unset: off."},
			"address":   schema.StringAttribute{Computed: true, PlanModifiers: keepS, MarkdownDescription: "The full address."},
		},
	}
}

func (r *hostingMailboxResource) apply(ctx context.Context, diags *diag.Diagnostics, st, plan *hostingMailboxModel) {
	hid, dom, acc := plan.HostingID.ValueString(), plan.Domain.ValueString(), plan.Account.ValueString()
	cur, err := r.pd.client.GetHostingMailbox(ctx, hid, dom, acc)
	if err != nil {
		addAPIError(diags, "read mailbox "+acc+"@"+dom, "faastic_hosting_mailbox", err)
		return
	}
	patch := map[string]any{}
	if st != nil && !plan.Password.Equal(st.Password) {
		patch["password"] = plan.Password.ValueString()
	}
	if st != nil || !plan.QuotaMB.IsNull() {
		var want *int64
		if !plan.QuotaMB.IsNull() {
			v := plan.QuotaMB.ValueInt64()
			want = &v
		}
		if (want == nil) != (cur.QuotaMb == nil) || (want != nil && *want != *cur.QuotaMb) {
			patch["quotaMb"] = want
		}
	}
	if v := knownBool(plan.ForwardOnly); v != nil && *v != cur.ForwardOnly {
		patch["forwardOnly"] = *v
	}
	if !plan.Forwards.IsNull() && !plan.Forwards.IsUnknown() {
		err := syncStringSet(cur.Forwards, setStrings(ctx, diags, plan.Forwards),
			func(to string) error { return r.pd.client.AddHostingMailboxForward(ctx, hid, dom, acc, to) },
			func(to string) error { return r.pd.client.DeleteHostingMailboxForward(ctx, hid, dom, acc, to) })
		if err != nil {
			addAPIError(diags, "set the forwards of "+acc+"@"+dom, "faastic_hosting_mailbox", err)
			return
		}
	}
	if len(patch) > 0 {
		if err := r.pd.client.PatchHostingMailbox(ctx, hid, dom, acc, patch); err != nil {
			addAPIError(diags, "change mailbox "+acc+"@"+dom, "faastic_hosting_mailbox", err)
			return
		}
	}
	curReply := ""
	if cur.AutoreplyMessage != nil {
		curReply = *cur.AutoreplyMessage
	}
	if want := plan.Autoreply.ValueString(); want != curReply {
		if err := r.pd.client.SetHostingAutoreply(ctx, hid, dom, acc, want); err != nil {
			addAPIError(diags, "set the autoreply of "+acc+"@"+dom, "faastic_hosting_mailbox", err)
		}
	}
}

func (r *hostingMailboxResource) read(ctx context.Context, diags *diag.Diagnostics, m *hostingMailboxModel) bool {
	b, err := r.pd.client.GetHostingMailbox(ctx, m.HostingID.ValueString(), m.Domain.ValueString(), m.Account.ValueString())
	if isHostingGone(err) {
		return false
	}
	if err != nil {
		addAPIError(diags, "read mailbox "+m.Account.ValueString(), "faastic_hosting_mailbox", err)
		return true
	}
	m.Address, m.Forwards, m.ForwardOnly = types.StringValue(b.Address), stringSetValue(b.Forwards), types.BoolValue(b.ForwardOnly)
	m.QuotaMB = types.Int64Null()
	if b.QuotaMb != nil {
		m.QuotaMB = types.Int64Value(*b.QuotaMb)
	}
	m.Autoreply = types.StringNull()
	if b.AutoreplyMessage != nil && *b.AutoreplyMessage != "" {
		m.Autoreply = types.StringValue(*b.AutoreplyMessage)
	}
	return true
}

func (r *hostingMailboxResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan hostingMailboxModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"account": plan.Account.ValueString(), "password": plan.Password.ValueString()}
	if !plan.QuotaMB.IsNull() {
		body["quotaMb"] = plan.QuotaMB.ValueInt64()
	}
	if err := r.pd.client.AddHostingMailbox(ctx, plan.HostingID.ValueString(), plan.Domain.ValueString(), body); err != nil {
		addAPIError(&resp.Diagnostics, "create mailbox "+plan.Account.ValueString()+"@"+plan.Domain.ValueString(), "faastic_hosting_mailbox", err)
		return
	}
	r.apply(ctx, &resp.Diagnostics, nil, &plan)
	r.read(ctx, &resp.Diagnostics, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *hostingMailboxResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st hostingMailboxModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.read(ctx, &resp.Diagnostics, &st) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

func (r *hostingMailboxResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st hostingMailboxModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.apply(ctx, &resp.Diagnostics, &st, &plan); resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &resp.Diagnostics, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *hostingMailboxResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st hostingMailboxModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	err := r.pd.client.DeleteHostingMailbox(ctx, st.HostingID.ValueString(), st.Domain.ValueString(), st.Account.ValueString())
	if err != nil && !isHostingGone(err) {
		addAPIError(&resp.Diagnostics, "delete mailbox "+st.Account.ValueString(), "faastic_hosting_mailbox", err)
	}
}

func (r *hostingMailboxResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importParts(ctx, resp, "faastic_hosting_mailbox", req.ID, "hosting_id", "domain", "account")
}

/* ───────────── faastic_hosting_database ───────────── */

type hostingDatabaseResource struct{ hostingChild }

type hostingDatabaseModel struct {
	HostingID types.String `tfsdk:"hosting_id"`
	Name      types.String `tfsdk:"name"`
	Type      types.String `tfsdk:"type"`
	User      types.String `tfsdk:"user"`
	Password  types.String `tfsdk:"password"`
	FullName  types.String `tfsdk:"full_name"`
	FullUser  types.String `tfsdk:"full_user"`
	Host      types.String `tfsdk:"host"`
}

func (r *hostingDatabaseResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_hosting_database"
}

func (r *hostingDatabaseResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A MySQL or PostgreSQL database in a `faastic_hosting` account. The server prefixes the name and user with " +
			"the account's user name (`full_name`, `full_user`). The password is set by you and kept in the state (sensitive). Destroy deletes the database.",
		Attributes: map[string]schema.Attribute{
			"hosting_id": hostingIDAttribute(),
			"name": schema.StringAttribute{Required: true, PlanModifiers: replaceS, MarkdownDescription: "Name without the account prefix, e.g. `shop`.",
				Validators: []validator.String{stringvalidator.RegexMatches(hostingDBNameRe, "lowercase letters, digits and _, at most 32")}},
			"type": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("mysql"), PlanModifiers: replaceS,
				Validators: []validator.String{stringvalidator.OneOf("mysql", "pgsql")}, MarkdownDescription: "`mysql` (default) or `pgsql`."},
			"user": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keepS,
				Validators:          []validator.String{stringvalidator.RegexMatches(hostingDBNameRe, "lowercase letters, digits and _, at most 32")},
				MarkdownDescription: "User without the account prefix. Default: the name."},
			"password": schema.StringAttribute{Required: true, Sensitive: true, Validators: []validator.String{stringvalidator.LengthBetween(8, 128)},
				MarkdownDescription: "Database password."},
			"full_name": schema.StringAttribute{Computed: true, PlanModifiers: keepS, MarkdownDescription: "Name on the server, with the prefix."},
			"full_user": schema.StringAttribute{Computed: true, PlanModifiers: keepS, MarkdownDescription: "User on the server, with the prefix."},
			"host":      schema.StringAttribute{Computed: true, PlanModifiers: keepS, MarkdownDescription: "Host to connect to from the account's sites."},
		},
	}
}

func (r *hostingDatabaseResource) read(ctx context.Context, diags *diag.Diagnostics, m *hostingDatabaseModel) bool {
	list, prefix, err := r.pd.client.ListHostingDatabases(ctx, m.HostingID.ValueString())
	if isHostingGone(err) {
		return false
	}
	if err != nil {
		addAPIError(diags, "read the databases of "+m.HostingID.ValueString(), "faastic_hosting_database", err)
		return true
	}
	full := m.FullName.ValueString()
	if full == "" {
		full = prefix + m.Name.ValueString()
	}
	for _, d := range list {
		if d.Name == full {
			m.FullName, m.FullUser, m.Type, m.Host = types.StringValue(d.Name), types.StringValue(d.User), types.StringValue(d.Type), types.StringValue(d.Host)
			m.Name, m.User = types.StringValue(strings.TrimPrefix(d.Name, prefix)), types.StringValue(strings.TrimPrefix(d.User, prefix))
			return true
		}
	}
	return false
}

func (r *hostingDatabaseResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan hostingDatabaseModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"name": plan.Name.ValueString(), "password": plan.Password.ValueString(), "type": plan.Type.ValueString()}
	if u := knownString(plan.User); u != "" {
		body["user"] = u
	}
	d, err := r.pd.client.AddHostingDatabase(ctx, plan.HostingID.ValueString(), body)
	if err != nil {
		addAPIError(&resp.Diagnostics, "create database "+plan.Name.ValueString(), "faastic_hosting_database", err)
		return
	}
	plan.FullName = types.StringValue(d.Name)
	if !r.read(ctx, &resp.Diagnostics, &plan) && !resp.Diagnostics.HasError() {
		resp.Diagnostics.AddError("Database not found after create", "Database "+d.Name+" was created but is not listed. Open a ticket.")
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *hostingDatabaseResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st hostingDatabaseModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.read(ctx, &resp.Diagnostics, &st) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

func (r *hostingDatabaseResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st hostingDatabaseModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	patch := map[string]any{}
	if !plan.Password.Equal(st.Password) {
		patch["password"] = plan.Password.ValueString()
	}
	if u := knownString(plan.User); u != "" && u != st.User.ValueString() {
		patch["user"] = u
	}
	if len(patch) > 0 {
		if err := r.pd.client.PatchHostingDatabase(ctx, st.HostingID.ValueString(), st.FullName.ValueString(), patch); err != nil {
			addAPIError(&resp.Diagnostics, "change database "+st.FullName.ValueString(), "faastic_hosting_database", err)
			return
		}
	}
	plan.FullName = st.FullName
	r.read(ctx, &resp.Diagnostics, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *hostingDatabaseResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st hostingDatabaseModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if err := r.pd.client.DeleteHostingDatabase(ctx, st.HostingID.ValueString(), st.FullName.ValueString()); err != nil && !isHostingGone(err) {
		addAPIError(&resp.Diagnostics, "delete database "+st.FullName.ValueString(), "faastic_hosting_database", err)
	}
}

func (r *hostingDatabaseResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importParts(ctx, resp, "faastic_hosting_database", req.ID, "hosting_id", "full_name")
}

/* ───────────── faastic_hosting_cron_job ───────────── */

type hostingCronJobResource struct{ hostingChild }

type hostingCronJobModel struct {
	ID        types.String `tfsdk:"id"`
	HostingID types.String `tfsdk:"hosting_id"`
	Minute    types.String `tfsdk:"minute"`
	Hour      types.String `tfsdk:"hour"`
	Day       types.String `tfsdk:"day"`
	Month     types.String `tfsdk:"month"`
	Weekday   types.String `tfsdk:"weekday"`
	Command   types.String `tfsdk:"command"`
	Suspended types.Bool   `tfsdk:"suspended"`
}

func (r *hostingCronJobResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_hosting_cron_job"
}

func (r *hostingCronJobResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	field := func(d string) schema.StringAttribute {
		return schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("*"),
			Validators: []validator.String{stringvalidator.LengthBetween(1, 64)}, MarkdownDescription: d + " Default `*`."}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A cron job in a `faastic_hosting` account, run as the account's user. Creating or changing one needs the " +
			"owner, admin or billing role (it runs code on the server).",
		Attributes: map[string]schema.Attribute{
			"id":         schema.StringAttribute{Computed: true, PlanModifiers: keepS, MarkdownDescription: "Job number on the server."},
			"hosting_id": hostingIDAttribute(),
			"minute":     field("Minute: `0-59`, `*/5`, `1,30`…"), "hour": field("Hour: `0-23`…"), "day": field("Day of month: `1-31`…"),
			"month": field("Month: `1-12`…"), "weekday": field("Day of week: `0-7` (0 and 7 = Sunday)…"),
			"command":   schema.StringAttribute{Required: true, MarkdownDescription: "Command.", Validators: []validator.String{stringvalidator.LengthBetween(1, 4096)}},
			"suspended": schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: keepB, MarkdownDescription: "Paused. Default false."},
		},
	}
}

func (m *hostingCronJobModel) job() client.HostingCronJob {
	return client.HostingCronJob{Min: m.Minute.ValueString(), Hour: m.Hour.ValueString(), Day: m.Day.ValueString(),
		Month: m.Month.ValueString(), Wday: m.Weekday.ValueString(), Command: m.Command.ValueString()}
}

func (r *hostingCronJobResource) read(ctx context.Context, diags *diag.Diagnostics, m *hostingCronJobModel) bool {
	list, err := r.pd.client.ListHostingCronJobs(ctx, m.HostingID.ValueString())
	if isHostingGone(err) {
		return false
	}
	if err != nil {
		addAPIError(diags, "read the cron jobs of "+m.HostingID.ValueString(), "faastic_hosting_cron_job", err)
		return true
	}
	for _, j := range list {
		if j.ID == m.ID.ValueString() {
			m.Minute, m.Hour, m.Day, m.Month, m.Weekday = types.StringValue(j.Min), types.StringValue(j.Hour), types.StringValue(j.Day), types.StringValue(j.Month), types.StringValue(j.Wday)
			m.Command, m.Suspended = types.StringValue(j.Command), types.BoolValue(j.Suspended)
			return true
		}
	}
	return false
}

func (r *hostingCronJobResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan hostingCronJobModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	hid := plan.HostingID.ValueString()
	unlock := r.pd.locks.Lock("hosting-cron:" + hid) // the new job is found as the one that wasn't there
	defer unlock()
	before, err := r.pd.client.ListHostingCronJobs(ctx, hid)
	if err != nil {
		addAPIError(&resp.Diagnostics, "read the cron jobs of "+hid, "faastic_hosting_cron_job", err)
		return
	}
	after, err := r.pd.client.AddHostingCronJob(ctx, hid, plan.job())
	if err != nil {
		addAPIError(&resp.Diagnostics, "add a cron job", "faastic_hosting_cron_job", err)
		return
	}
	newID := ""
	for _, j := range after {
		if !slices.ContainsFunc(before, func(b client.HostingCronJob) bool { return b.ID == j.ID }) {
			if a, b := atoiOr0(j.ID), atoiOr0(newID); a > b {
				newID = j.ID
			}
		}
	}
	if newID == "" {
		resp.Diagnostics.AddError("Cron job not found after create", "The job was added but could not be identified. Import it.")
		return
	}
	plan.ID = types.StringValue(newID)
	if v := knownBool(plan.Suspended); v != nil && *v {
		if err := r.pd.client.PatchHostingCronJob(ctx, hid, newID, map[string]any{"suspended": true}); err != nil {
			addAPIError(&resp.Diagnostics, "pause cron job "+newID, "faastic_hosting_cron_job", err)
		}
	}
	r.read(ctx, &resp.Diagnostics, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func atoiOr0(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

func (r *hostingCronJobResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st hostingCronJobModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.read(ctx, &resp.Diagnostics, &st) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

func (r *hostingCronJobResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st hostingCronJobModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	j := plan.job()
	patch := map[string]any{"min": j.Min, "hour": j.Hour, "day": j.Day, "month": j.Month, "wday": j.Wday, "command": j.Command}
	if v := knownBool(plan.Suspended); v != nil {
		patch["suspended"] = *v
	}
	plan.ID = st.ID
	if err := r.pd.client.PatchHostingCronJob(ctx, plan.HostingID.ValueString(), st.ID.ValueString(), patch); err != nil {
		addAPIError(&resp.Diagnostics, "change cron job "+st.ID.ValueString(), "faastic_hosting_cron_job", err)
		return
	}
	r.read(ctx, &resp.Diagnostics, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *hostingCronJobResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st hostingCronJobModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if err := r.pd.client.DeleteHostingCronJob(ctx, st.HostingID.ValueString(), st.ID.ValueString()); err != nil && !isHostingGone(err) {
		addAPIError(&resp.Diagnostics, "delete cron job "+st.ID.ValueString(), "faastic_hosting_cron_job", err)
	}
}

func (r *hostingCronJobResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importParts(ctx, resp, "faastic_hosting_cron_job", req.ID, "hosting_id", "id")
}

// hostingDBNameRe is a database or user name without the account prefix.
var hostingDBNameRe = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)
