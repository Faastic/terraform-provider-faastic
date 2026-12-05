// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

func init() { registerResource(NewDomainContactResource) }

var (
	_ resource.Resource                = (*domainContactResource)(nil)
	_ resource.ResourceWithConfigure   = (*domainContactResource)(nil)
	_ resource.ResourceWithImportState = (*domainContactResource)(nil)
)

// NewDomainContactResource returns the faastic_domain_contact resource.
func NewDomainContactResource() resource.Resource { return &domainContactResource{} }

type domainContactResource struct{ pd *providerData }

type domainContactModel struct {
	ID          types.String `tfsdk:"id"`
	Label       types.String `tfsdk:"label"`
	FirstName   types.String `tfsdk:"first_name"`
	LastName    types.String `tfsdk:"last_name"`
	Email       types.String `tfsdk:"email"`
	Phone       types.String `tfsdk:"phone"`
	CompanyName types.String `tfsdk:"company_name"`
	Street      types.String `tfsdk:"street"`
	Number      types.String `tfsdk:"number"`
	Zipcode     types.String `tfsdk:"zipcode"`
	City        types.String `tfsdk:"city"`
	Country     types.String `tfsdk:"country"`
}

func (r *domainContactResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_domain_contact"
}

func (r *domainContactResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	str := func(required bool, desc string, extra ...validator.String) schema.StringAttribute {
		v := append([]validator.String{stringvalidator.LengthAtLeast(1), noSurroundingSpace()}, extra...)
		return schema.StringAttribute{
			Required: required, Optional: !required, MarkdownDescription: desc,
			PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			Validators:    v,
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A saved registry contact (registrant) of the organization, used when registering or " +
			"transferring domains. Free.\n\nThe API cannot edit a saved contact: every change replaces it. Domains " +
			"registered with it keep their registry contacts; a replacement does not change them.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true, MarkdownDescription: "Contact UUID.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"label":        str(false, "Your own name for the contact, e.g. `Company owner`."),
			"first_name":   str(true, "First name."),
			"last_name":    str(true, "Last name."),
			"email":        str(true, "Email address.", stringvalidator.RegexMatches(regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`), "must be an email address")),
			"phone":        str(true, "Phone number in international form, e.g. `+32.123456789`."),
			"company_name": str(false, "Company name; unset for a private person."),
			"street":       str(true, "Street."),
			"number":       str(false, "House number."),
			"zipcode":      str(true, "Postal code; the API checks that it fits the country."),
			"city":         str(true, "City."),
			"country": str(true, "ISO 3166-1 alpha-2 country code in upper case, e.g. `BE`.",
				stringvalidator.RegexMatches(regexp.MustCompile(`^[A-Z]{2}$`), "must be two upper-case letters")),
		},
	}
}

func (r *domainContactResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func contactToModel(c *client.DomainContact) domainContactModel {
	return domainContactModel{
		ID: types.StringValue(c.ID), Label: stringOrNull(c.Label),
		FirstName: types.StringValue(c.FirstName), LastName: types.StringValue(c.LastName),
		Email: types.StringValue(c.Email), Phone: types.StringValue(c.Phone),
		CompanyName: stringOrNull(c.CompanyName), Street: types.StringValue(c.Street),
		Number: stringOrNull(c.Number), Zipcode: types.StringValue(c.Zipcode),
		City: types.StringValue(c.City), Country: types.StringValue(c.Country),
	}
}

func (r *domainContactResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var p domainContactModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &p)...)
	if resp.Diagnostics.HasError() {
		return
	}
	c, err := r.pd.client.CreateDomainContact(ctx, client.DomainContact{
		Label: p.Label.ValueString(), FirstName: p.FirstName.ValueString(), LastName: p.LastName.ValueString(),
		Email: p.Email.ValueString(), Phone: p.Phone.ValueString(), CompanyName: p.CompanyName.ValueString(),
		Street: p.Street.ValueString(), Number: p.Number.ValueString(), Zipcode: p.Zipcode.ValueString(),
		City: p.City.ValueString(), Country: p.Country.ValueString(),
	})
	if err != nil {
		addAPIError(&resp.Diagnostics, "create domain contact "+p.FirstName.ValueString()+" "+p.LastName.ValueString(),
			"faastic_domain_contact", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, contactToModel(c))...)
}

func (r *domainContactResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st domainContactModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	c, err := r.pd.client.GetDomainContact(ctx, st.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "read domain contact "+st.ID.ValueString(), "faastic_domain_contact", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, contactToModel(c))...)
}

// Update is never called: every argument replaces the contact.
func (r *domainContactResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Update not supported", "A domain contact cannot be changed in place. This is a bug in the provider.")
}

func (r *domainContactResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st domainContactModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.pd.client.DeleteDomainContact(ctx, st.ID.ValueString()); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "delete domain contact "+st.ID.ValueString(), "faastic_domain_contact", err)
	}
}

func (r *domainContactResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := parseImportID("faastic_domain_contact", req.ID, 1)
	if err != nil {
		addImportIDError(&resp.Diagnostics, "faastic_domain_contact", req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
}
