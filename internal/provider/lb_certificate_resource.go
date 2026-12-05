// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() { registerResource(NewLBCertificateResource) }

var (
	_ resource.Resource                   = (*lbCertificateResource)(nil)
	_ resource.ResourceWithConfigure      = (*lbCertificateResource)(nil)
	_ resource.ResourceWithImportState    = (*lbCertificateResource)(nil)
	_ resource.ResourceWithValidateConfig = (*lbCertificateResource)(nil)
)

// certDomainRe is a lower-case host name without wildcard, as the API
// accepts for managed certificates.
var certDomainRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

// NewLBCertificateResource returns the faastic_load_balancer_certificate resource.
func NewLBCertificateResource() resource.Resource { return &lbCertificateResource{} }

type lbCertificateResource struct{ pd *providerData }

type lbCertificateModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Type        types.String `tfsdk:"type"`
	Domains     types.Set    `tfsdk:"domains"`
	Certificate types.String `tfsdk:"certificate"`
	PrivateKey  types.String `tfsdk:"private_key"`
	Status      types.String `tfsdk:"status"`
	NotBefore   types.String `tfsdk:"not_before"`
	NotAfter    types.String `tfsdk:"not_after"`
	Fingerprint types.String `tfsdk:"fingerprint"`
	LastError   types.String `tfsdk:"last_error"`
}

// replaceUnlessImported replaces the certificate when the value changes,
// except when the state has none (just imported: the API never returns the
// private key, and the PEM is taken from the configuration then).
func replaceUnlessImported() planmodifier.String {
	return stringplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
		resp.RequiresReplace = !req.StateValue.IsNull()
	}, "Replaces the certificate when changed (not after an import, where the state has no value yet).",
		"Replaces the certificate when changed (not after an import, where the state has no value yet).")
}

func (r *lbCertificateResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_load_balancer_certificate"
}

func (r *lbCertificateResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	computed := func(d string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: d}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A TLS certificate for `https` listeners, usable on every load balancer of the organization. Free.\n\n" +
			"- `type = \"managed\"`: a free Let's Encrypt certificate for `domains`. Each domain must be in your account " +
			"(DNS or Domains) or point at one of your load balancers. It is issued by the load balancer once a listener " +
			"uses it; `status` goes from `pending` to `issued`, and renewal is automatic. No wildcards.\n" +
			"- `type = \"uploaded\"`: your own PEM certificate (with chain) and unencrypted private key. The key is " +
			"stored encrypted by Faastic and kept in Terraform state as a sensitive value.\n\n" +
			"Only `name` changes in place; anything else replaces the certificate. A certificate still used by a " +
			"listener cannot be destroyed: remove it from `certificate_ids` first (Terraform does this in the right " +
			"order when both are in the same configuration).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, MarkdownDescription: "Certificate UUID.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Name, at most 80 characters.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 80), noSurroundingSpace()},
			},
			"type": schema.StringAttribute{
				Required: true, MarkdownDescription: "`managed` (Let's Encrypt) or `uploaded`.",
				Validators:    []validator.String{stringvalidator.OneOf("managed", "uploaded")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"domains": schema.SetAttribute{
				Optional: true, Computed: true, ElementType: types.StringType,
				MarkdownDescription: "`managed`: the host names to certify (1-50, lower case, no wildcards). " +
					"`uploaded`: read from the certificate.",
				Validators: []validator.Set{
					setvalidator.SizeBetween(1, 50),
					setvalidator.ValueStringsAre(stringvalidator.RegexMatches(certDomainRe, "must be a lower-case host name without wildcard")),
				},
				PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown(), setplanmodifier.RequiresReplace()},
			},
			"certificate": schema.StringAttribute{
				Optional: true, MarkdownDescription: "`uploaded`: the certificate in PEM format, leaf first, then the chain.",
				PlanModifiers: []planmodifier.String{replaceUnlessImported()},
			},
			"private_key": schema.StringAttribute{
				Optional: true, Sensitive: true,
				MarkdownDescription: "`uploaded`: the unencrypted private key in PEM format. Never returned by the API.",
				PlanModifiers:       []planmodifier.String{replaceUnlessImported()},
			},
			"status":      computed("`pending`, `issued` or `failed`."),
			"not_before":  computed("Start of validity (RFC 3339), once issued."),
			"not_after":   computed("Expiry (RFC 3339), once issued."),
			"fingerprint": computed("SHA-256 fingerprint, once issued."),
			"last_error":  computed("Why the last issuance or renewal failed, if it did."),
		},
	}
}

func (r *lbCertificateResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m lbCertificateModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.Type.IsUnknown() {
		return
	}
	switch m.Type.ValueString() {
	case "managed":
		if m.Domains.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("domains"), "domains required", "A managed certificate needs at least one domain.")
		}
		for _, a := range []string{"certificate", "private_key"} {
			var v types.String
			resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(a), &v)...)
			if !v.IsNull() {
				resp.Diagnostics.AddAttributeError(path.Root(a), a+" is for uploaded certificates", "A managed certificate is issued by Let's Encrypt; leave "+a+" unset.")
			}
		}
	case "uploaded":
		if !m.Domains.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("domains"), "domains is read from the certificate", "Leave domains unset for an uploaded certificate.")
		}
		if m.Certificate.IsNull() || m.PrivateKey.IsNull() {
			resp.Diagnostics.AddError("certificate and private_key required", "An uploaded certificate needs both certificate and private_key.")
		}
	}
}

func (r *lbCertificateResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// fillLBCertificate copies the API view; certificate and private_key keep
// the configured values (the API normalizes the PEM and never returns the key).
func fillLBCertificate(c *client.LBCertificate, m *lbCertificateModel) {
	m.ID = types.StringValue(strings.ToLower(c.ID))
	m.Name = types.StringValue(c.Name)
	m.Type = types.StringValue(c.Type)
	m.Domains = stringSetValue(c.Domains)
	m.Status = types.StringValue(c.Status)
	m.NotBefore = stringOrNull(c.NotBefore)
	m.NotAfter = stringOrNull(c.NotAfter)
	m.Fingerprint = stringOrNull(c.Fingerprint)
	m.LastError = stringOrNull(c.LastError)
	if m.Certificate.IsUnknown() {
		m.Certificate = types.StringNull()
	}
	if m.PrivateKey.IsUnknown() {
		m.PrivateKey = types.StringNull()
	}
}

func (r *lbCertificateResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan lbCertificateModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in := client.LBCertificateInput{Type: plan.Type.ValueString(), Name: plan.Name.ValueString()}
	if in.Type == "managed" {
		resp.Diagnostics.Append(plan.Domains.ElementsAs(ctx, &in.Domains, false)...)
	} else {
		in.Certificate, in.PrivateKey = plan.Certificate.ValueString(), plan.PrivateKey.ValueString()
	}
	if resp.Diagnostics.HasError() {
		return
	}
	c, err := r.pd.client.CreateLBCertificate(ctx, in)
	if err != nil {
		addAPIError(&resp.Diagnostics, "create certificate "+in.Name, "faastic_load_balancer_certificate", err)
		return
	}
	fillLBCertificate(c, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *lbCertificateResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st lbCertificateModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	c, err := r.pd.client.GetLBCertificate(ctx, st.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read certificate "+st.ID.ValueString(), "faastic_load_balancer_certificate", err)
		return
	}
	fillLBCertificate(c, &st)
	resp.Diagnostics.Append(resp.State.Set(ctx, st)...)
}

func (r *lbCertificateResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st lbCertificateModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Only the name changes in place; certificate and private_key only get
	// here after an import (state had none) and are just recorded.
	c, err := r.pd.client.GetLBCertificate(ctx, st.ID.ValueString())
	if err == nil && c.Name != plan.Name.ValueString() {
		c, err = r.pd.client.RenameLBCertificate(ctx, st.ID.ValueString(), plan.Name.ValueString())
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "rename certificate "+st.ID.ValueString(), "faastic_load_balancer_certificate", err)
		return
	}
	fillLBCertificate(c, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *lbCertificateResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st lbCertificateModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.pd.client.DeleteLBCertificate(ctx, st.ID.ValueString()); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "delete certificate "+st.ID.ValueString(), "faastic_load_balancer_certificate", err)
	}
}

func (r *lbCertificateResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := parseImportID("faastic_load_balancer_certificate", req.ID, 1)
	if err != nil {
		addImportIDError(&resp.Diagnostics, "faastic_load_balancer_certificate", req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
}
