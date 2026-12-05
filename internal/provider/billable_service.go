// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

// billableBase is the part every ordered service shares (managed databases,
// S3, load balancers): created on credit or post-pay, imported on any
// billing, destroyed only when not a subscription. Resource models embed it.
type billableBase struct {
	ID                types.String `tfsdk:"id"`
	ProjectID         types.String `tfsdk:"project_id"`
	Product           types.String `tfsdk:"product"`
	ProductID         types.String `tfsdk:"product_id"`
	Zone              types.String `tfsdk:"zone"`
	Name              types.String `tfsdk:"name"`
	Billing           types.String `tfsdk:"billing"`
	AcceptTerms       types.Bool   `tfsdk:"accept_terms"`
	Labels            types.Map    `tfsdk:"labels"`
	DeleteProtection  types.Bool   `tfsdk:"delete_protection"`
	Status            types.String `tfsdk:"status"`
	PaidThrough       types.String `tfsdk:"paid_through"`
	CancelAtPeriodEnd types.Bool   `tfsdk:"cancel_at_period_end"`
}

// billableKind describes one billable resource type.
type billableKind struct {
	noun         string // "managed database"
	resourceType string // "faastic_database"
	productType  string // catalog product type
	// serviceTypes are the service types a read accepts.
	serviceTypes []string
	example      string // product slug example
}

func (k billableKind) title() string { return strings.ToUpper(k.noun[:1]) + k.noun[1:] }

// billableAttributes returns the shared schema attributes.
func billableAttributes(k billableKind) map[string]schema.Attribute {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	a := map[string]schema.Attribute{
		"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Service UUID.", PlanModifiers: keep},
		"project_id": schema.StringAttribute{
			Required: true, MarkdownDescription: "Project UUID. Changing it replaces the " + k.noun + ".",
			Validators: []validator.String{uuidValidator()}, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
		},
		"product": schema.StringAttribute{
			Required: true,
			MarkdownDescription: "The plan: its slug (e.g. `" + k.example + "`), id or exact name. Changing to another plan " +
				"is not supported yet (platform PLAN P13).",
		},
		"product_id": schema.StringAttribute{Computed: true, MarkdownDescription: "UUID of the plan.", PlanModifiers: keep},
		"zone": schema.StringAttribute{
			Required: true, MarkdownDescription: "Location slug, e.g. `be-ghe-1`. Changing it replaces the " + k.noun + ".",
			PlanModifiers: []planmodifier.String{replaceUnlessImported()},
		},
		"name": schema.StringAttribute{
			Required: true, MarkdownDescription: "Label, at most 63 characters. Renaming is not supported by the API yet (platform PLAN P17).",
			Validators: []validator.String{stringvalidator.LengthBetween(1, 63), noSurroundingSpace()},
		},
		"billing":      billingAttribute(),
		"accept_terms": acceptTermsAttribute(),
		"labels": schema.MapAttribute{
			Optional: true, Computed: true, ElementType: types.StringType, MarkdownDescription: "Labels (at most 20). Unset: not managed.",
			PlanModifiers: []planmodifier.Map{mapplanmodifier.UseStateForUnknown()},
		},
		"delete_protection": schema.BoolAttribute{
			Optional: true, Computed: true, MarkdownDescription: "Blocks cancelling and destroying. Unset: not managed.",
			PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		},
		"status": schema.StringAttribute{Computed: true, MarkdownDescription: "Service status, e.g. `active` or `suspended`."},
	}
	billingTimeAttributes(a)
	return a
}

// billableDescription is the shared part of a billable resource's
// description.
func billableDescription(k billableKind, intro string) string {
	return intro + "\n\n" +
		"**Create** orders it on prepaid credit or post-pay (`billing`), with `accept_terms = true`; it is billed per hour and " +
		"Terraform waits until it is ready. Not enough credit fails the apply with the shortfall.\n\n" +
		"**Import** works for every " + k.noun + ", also one on a subscription; Terraform then manages its settings but never " +
		"destroys or replaces it: cancel subscriptions in the portal.\n\n" +
		"**Destroy** of a `credit` or `postpaid` " + k.noun + " terminates it at once and deletes its data."
}

// billablePlan is the shared ModifyPlan: st is nil on create, plan nil on
// destroy.
func billablePlan(ctx context.Context, pd *providerData, diags *diag.Diagnostics, k billableKind, st, plan *billableBase, requiresReplace bool) {
	if plan == nil {
		if st != nil && st.Billing.ValueString() == billingSubscription {
			refuseSubscriptionDestroy(diags, k.title(), st.Name.ValueString(), st.PaidThrough.ValueString(), false)
		}
		return
	}
	if st == nil {
		checkCreateBilling(diags, plan.Billing, plan.AcceptTerms)
		return
	}
	if requiresReplace && st.Billing.ValueString() == billingSubscription {
		refuseSubscriptionDestroy(diags, k.title(), st.Name.ValueString(), st.PaidThrough.ValueString(), true)
	}
	if !plan.Billing.IsUnknown() && plan.Billing.ValueString() != st.Billing.ValueString() {
		diags.AddAttributeError(path.Root("billing"), "Billing cannot be switched yet",
			fmt.Sprintf("This %s is billed as %q. Switching between credit and subscription is not supported by the API yet "+
				"(platform PLAN P9); set billing = %q.", k.noun, st.Billing.ValueString(), st.Billing.ValueString()))
	}
	if !plan.Name.IsUnknown() && plan.Name.ValueString() != st.Name.ValueString() {
		diags.AddAttributeError(path.Root("name"), "Renaming is not supported yet",
			"The API cannot rename a service (platform PLAN P17). Keep name = \""+st.Name.ValueString()+"\".")
	}
	if !plan.Product.IsUnknown() && plan.Product.ValueString() != st.Product.ValueString() && pd != nil {
		cat, err := pd.getCatalog(ctx)
		if err != nil {
			addAPIError(diags, "read the catalog", "", err)
			return
		}
		p, err := resolveProduct(cat, k.productType, plan.Product.ValueString())
		if err != nil {
			diags.AddAttributeError(path.Root("product"), "Unknown product", err.Error())
			return
		}
		if !strings.EqualFold(p.ID, st.ProductID.ValueString()) {
			diags.AddAttributeError(path.Root("product"), "Plan changes are not supported yet",
				"Changing the plan of a "+k.noun+" is not supported by the provider yet (platform PLAN P13). Change it in the "+
					"portal, then set product to match.")
		}
	}
}

// orderBillable resolves product and zone and places the order; extra adds
// type-specific order fields. It returns the new service id ("" on error).
func orderBillable(ctx context.Context, pd *providerData, diags *diag.Diagnostics, k billableKind, plan *billableBase, extra func(*client.OrderInput)) string {
	cat, err := pd.getCatalog(ctx)
	if err != nil {
		addAPIError(diags, "read the catalog", k.resourceType, err)
		return ""
	}
	product, err := resolveProduct(cat, k.productType, plan.Product.ValueString())
	if err != nil {
		diags.AddAttributeError(path.Root("product"), "Unknown product", err.Error())
		return ""
	}
	zone, err := resolveZone(cat, plan.Zone.ValueString())
	if err != nil {
		diags.AddAttributeError(path.Root("zone"), "Unknown location", err.Error())
		return ""
	}
	in := client.OrderInput{
		AcceptTerms: true, PayWith: plan.Billing.ValueString(), ProjectID: plan.ProjectID.ValueString(),
		ProductID: productIDUnlessSlug(product), ProductSlug: product.Slug, Period: "monthly", ZoneID: zone.ID,
		Label: plan.Name.ValueString(),
	}
	if extra != nil {
		extra(&in)
	}
	order, err := pd.client.Order(ctx, client.NewIdempotencyKey(), in)
	if err != nil {
		addOrderError(diags, k.noun+" "+plan.Name.ValueString()+" ("+product.Name+")", k.resourceType, err)
		return ""
	}
	id := strings.ToLower(order.Service.ID)
	plan.ID, plan.ProductID = types.StringValue(id), types.StringValue(strings.ToLower(product.ID))
	return id
}

// nullUnknowns replaces the unknown shared values with null, for a state
// saved after a partial create.
func (b *billableBase) nullUnknowns() {
	for _, v := range []*types.String{&b.Status, &b.PaidThrough, &b.ProductID} {
		if v.IsUnknown() {
			*v = types.StringNull()
		}
	}
	for _, v := range []*types.Bool{&b.DeleteProtection, &b.CancelAtPeriodEnd} {
		if v.IsUnknown() {
			*v = types.BoolNull()
		}
	}
	if b.Labels.IsUnknown() {
		b.Labels = types.MapNull(types.StringType)
	}
}

// readBillable fills the shared values from GET /services/{id} and the
// subscription. It returns nil when the service is gone (terminated,
// cancelled or not found).
func readBillable(ctx context.Context, pd *providerData, diags *diag.Diagnostics, k billableKind, m *billableBase) *client.Service {
	id := m.ID.ValueString()
	svc, err := pd.client.GetService(ctx, id)
	if client.IsNotFound(err) || (err == nil && (svc.Status == "terminated" || svc.Status == "cancelled")) {
		return nil
	}
	if err != nil {
		addAPIError(diags, "read "+k.noun+" "+id, k.resourceType, err)
		return nil
	}
	if !slices.Contains(k.serviceTypes, svc.Type) {
		diags.AddError("Wrong service type", fmt.Sprintf("Service %s is a %s, not a %s.", id, svc.Type, k.noun))
		return nil
	}
	sub, err := pd.client.SubscriptionOf(ctx, id)
	if err != nil {
		addAPIError(diags, "read the subscription of "+k.noun+" "+id, k.resourceType, err)
		return nil
	}
	m.ID = types.StringValue(strings.ToLower(svc.ID))
	m.ProjectID = types.StringValue(strings.ToLower(svc.Project.ID))
	m.ProductID = types.StringValue(strings.ToLower(svc.ProductID))
	if m.Product.IsNull() || m.Product.IsUnknown() {
		m.Product = types.StringValue(firstNonEmpty(svc.ProductSlug, strings.ToLower(svc.ProductID)))
	}
	m.Name = types.StringValue(svc.Label)
	m.Status = types.StringValue(svc.Status)
	m.Billing = types.StringValue(billingOf(svc, sub))
	m.Labels = stringMapValue(svc.Labels)
	m.DeleteProtection = types.BoolValue(svc.Protection.Delete)
	m.PaidThrough, m.CancelAtPeriodEnd = types.StringNull(), types.BoolNull()
	if sub != nil && billingOf(svc, sub) == billingSubscription {
		m.PaidThrough = stringOrNull(firstNonEmpty(sub.PaidThrough, svc.PaidThrough))
		m.CancelAtPeriodEnd = types.BoolValue(sub.CancelAtPeriodEnd)
	}
	return svc
}

// applyBillableSettings brings labels and delete protection to the plan;
// st is nil right after create.
func applyBillableSettings(ctx context.Context, pd *providerData, diags *diag.Diagnostics, k billableKind, id string, st, plan *billableBase) {
	if !plan.Labels.IsNull() && !plan.Labels.IsUnknown() && (st == nil || !plan.Labels.Equal(st.Labels)) {
		labels, d := stringsFromMap(ctx, plan.Labels)
		if d.HasError() {
			diags.Append(d...)
			return
		}
		if err := pd.client.SetLabels(ctx, id, labels); err != nil {
			addAPIError(diags, "set labels of "+k.noun+" "+id, k.resourceType, err)
			return
		}
	}
	p := plan.DeleteProtection
	if !p.IsNull() && !p.IsUnknown() && (st == nil || st.DeleteProtection.IsNull() || p.ValueBool() != st.DeleteProtection.ValueBool()) {
		svc, err := pd.client.GetService(ctx, id)
		if err != nil {
			addAPIError(diags, "read "+k.noun+" "+id, k.resourceType, err)
			return
		}
		prot := svc.Protection
		prot.Delete = p.ValueBool()
		if _, err := pd.client.SetProtection(ctx, id, prot); err != nil {
			addAPIError(diags, "set delete protection of "+k.noun+" "+id, k.resourceType, err)
		}
	}
}

// deleteBillable terminates a credit or post-pay service.
func deleteBillable(ctx context.Context, pd *providerData, diags *diag.Diagnostics, k billableKind, st *billableBase) {
	if st.Billing.ValueString() == billingSubscription {
		refuseSubscriptionDestroy(diags, k.title(), st.Name.ValueString(), st.PaidThrough.ValueString(), false)
		return
	}
	if st.DeleteProtection.ValueBool() {
		diags.AddError("Delete protection is on", fmt.Sprintf("%s %s has delete_protection = true. Set it to false and apply, then destroy.",
			k.title(), st.Name.ValueString()))
		return
	}
	terminate(ctx, diags, pd, k.noun, st.ID.ValueString())
}
