// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"strings"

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

func init() { registerResource(NewHostingResource) }

var (
	_ resource.Resource                = (*hostingResource)(nil)
	_ resource.ResourceWithImportState = (*hostingResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*hostingResource)(nil)
)

var hostingKind = billableKind{
	noun: "hosting account", resourceType: "faastic_hosting", productType: "shared_hosting",
	serviceTypes: []string{"shared_hosting"}, example: "web-s",
}

// NewHostingResource returns the faastic_hosting resource.
func NewHostingResource() resource.Resource { return &hostingResource{} }

type hostingResource struct{ pd *providerData }

type hostingModel struct {
	billableBase
	Domain   types.String `tfsdk:"domain"`
	Username types.String `tfsdk:"username"`
}

func (r *hostingResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_hosting"
}

func (r *hostingResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	a := billableAttributes(hostingKind)
	a["zone"] = schema.StringAttribute{Computed: true, MarkdownDescription: "Not used by shared hosting (always null): the account " +
		"runs on Faastic's hosting servers."}
	a["domain"] = schema.StringAttribute{Required: true,
		MarkdownDescription: "The account's main domain, which you already own (register one with `faastic_domain`). The order creates " +
			"its website and mail domain; manage those by importing them as `faastic_hosting_website` / `faastic_hosting_mail_domain`. " +
			"Changing it replaces the account.",
		Validators:    []validator.String{stringvalidator.LengthBetween(3, 253), noSurroundingSpace()},
		PlanModifiers: []planmodifier.String{replaceUnlessImported()}}
	a["username"] = schema.StringAttribute{Computed: true, MarkdownDescription: "The account's user name on the hosting server " +
		"(also the prefix of its database names).", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}}
	resp.Schema = schema.Schema{
		MarkdownDescription: billableDescription(hostingKind, "A shared hosting account (websites, mail, databases, cron) for a domain you own."),
		Attributes:          a,
	}
}

func (r *hostingResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.pd = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *hostingResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	var sb, pb *billableBase
	if !req.State.Raw.IsNull() {
		st := &hostingModel{}
		resp.Diagnostics.Append(req.State.Get(ctx, st)...)
		sb = &st.billableBase
	}
	if !req.Plan.Raw.IsNull() {
		plan := &hostingModel{}
		resp.Diagnostics.Append(req.Plan.Get(ctx, plan)...)
		pb = &plan.billableBase
	}
	if !resp.Diagnostics.HasError() {
		if pid := billablePlan(ctx, r.pd, &resp.Diagnostics, hostingKind, sb, pb, len(resp.RequiresReplace) > 0); pid != "" {
			resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("product_id"), pid)...)
		}
	}
}

func (r *hostingResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan hostingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()
	cat, err := r.pd.getCatalog(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "read the catalog", hostingKind.resourceType, err)
		return
	}
	product, err := resolveProduct(cat, hostingKind.productType, plan.Product.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("product"), "Unknown product", err.Error())
		return
	}
	order, err := r.pd.client.OrderHosting(ctx, client.NewIdempotencyKey(), client.HostingOrderInput{
		AcceptTerms: true, PayWith: plan.Billing.ValueString(), ProductID: productIDUnlessSlug(product), ProductSlug: product.Slug,
		ProjectID: plan.ProjectID.ValueString(), Period: "monthly", DomainMode: "existing", Domain: strings.ToLower(plan.Domain.ValueString()),
		Label: plan.Name.ValueString(),
	})
	if err != nil {
		addOrderError(&resp.Diagnostics, "hosting account "+plan.Name.ValueString()+" ("+product.Name+")", hostingKind.resourceType, err)
		return
	}
	id := strings.ToLower(order.Service.ID)
	plan.ID, plan.ProductID = types.StringValue(id), types.StringValue(strings.ToLower(product.ID))
	fail := func() {
		plan.nullUnknowns()
		resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	}
	if err := waitProvisioned(ctx, r.pd, id); err != nil {
		addAPIError(&resp.Diagnostics, "wait for hosting account "+plan.Name.ValueString(), hostingKind.resourceType, err)
		fail()
		return
	}
	if applyBillableSettings(ctx, r.pd, &resp.Diagnostics, hostingKind, id, nil, &plan.billableBase); resp.Diagnostics.HasError() {
		fail()
		return
	}
	if r.read(ctx, &resp.Diagnostics, &plan); resp.Diagnostics.HasError() {
		fail()
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (m *hostingModel) nullUnknowns() {
	m.billableBase.nullUnknowns()
	m.Zone = types.StringNull()
	if m.Username.IsUnknown() {
		m.Username = types.StringNull()
	}
}

func (r *hostingResource) read(ctx context.Context, diags *diagnostics, m *hostingModel) {
	svc := readBillable(ctx, r.pd, diags, hostingKind, &m.billableBase)
	if diags.HasError() {
		return
	}
	if svc == nil {
		m.ID = types.StringNull()
		return
	}
	m.Zone = types.StringNull()
	ov, err := r.pd.client.GetHostingOverview(ctx, m.ID.ValueString())
	if err != nil {
		if svc.Status != "active" { // suspended accounts may not answer
			m.nullUnknowns()
			return
		}
		addAPIError(diags, "read hosting account "+m.ID.ValueString(), hostingKind.resourceType, err)
		return
	}
	m.Username = types.StringValue(ov.User)
	if ov.Domain != "" {
		m.Domain = types.StringValue(ov.Domain)
	} else if m.Domain.IsNull() || m.Domain.IsUnknown() {
		m.Domain = types.StringValue(firstNonEmpty(svc.Name, svc.Label))
	}
}

func (r *hostingResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st hostingModel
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

func (r *hostingResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st hostingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := st.ID.ValueString()
	if applyBillableSettings(ctx, r.pd, &resp.Diagnostics, hostingKind, id, &st.billableBase, &plan.billableBase); resp.Diagnostics.HasError() {
		return
	}
	plan.ID = st.ID
	if r.read(ctx, &resp.Diagnostics, &plan); resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *hostingResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st hostingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, createTimeout)
	defer cancel()
	deleteBillable(ctx, r.pd, &resp.Diagnostics, hostingKind, &st.billableBase)
}

func (r *hostingResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := parseImportID(hostingKind.resourceType, req.ID, 1)
	if err != nil {
		addImportIDError(&resp.Diagnostics, hostingKind.resourceType, req.ID, err)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[0])...)
}
