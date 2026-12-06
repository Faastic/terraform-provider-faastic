// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
)

// Billing model of billable resources (design/SPEC.md §4).

const (
	billingCredit       = "credit"
	billingPostpaid     = "postpaid"
	billingSubscription = "subscription"
)

// createTimeout bounds an order plus its provisioning.
const createTimeout = 30 * time.Minute

// billingOf maps a service's billing mode to the `billing` attribute: the
// service view's billingMode (platform PR #131) when the API sends it, else
// its subscription's. A service without either counts as a subscription: it
// is never destroyed by Terraform.
func billingOf(svc *client.Service, sub *client.Subscription) string {
	mode := ""
	if svc != nil {
		mode = svc.BillingMode
	}
	if mode == "" && sub != nil {
		mode = sub.BillingMode
	}
	switch mode {
	case billingCredit, billingPostpaid:
		return mode
	}
	return billingSubscription
}

// readBilling is the `billing` value to store after a read. Credit and post-pay are the ORGANIZATION's
// mode, not the service's: the API reports both as "credit". So while the prior value and the API's are
// both metered, the configured one is kept - otherwise every post-pay service would show a change (and
// fail "inconsistent result after apply"), and a fallback of the organization to prepaid would too.
func readBilling(prior types.String, svc *client.Service, sub *client.Subscription) types.String {
	api := billingOf(svc, sub)
	if p := prior.ValueString(); api != billingSubscription && (p == billingCredit || p == billingPostpaid) {
		return types.StringValue(p)
	}
	return types.StringValue(api)
}

func billingAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Required: true,
		MarkdownDescription: "How the service is paid: `credit` (prepaid credit, billed per hour), `postpaid` (monthly " +
			"invoice for vetted organizations) or `subscription` (paid per period by invoice). Terraform creates only " +
			"with `credit` or `postpaid`, the organization's mode; `subscription` is for imported services, which " +
			"Terraform never destroys (cancel them in the portal). Switching an existing service is not supported yet.",
		Validators: []validator.String{stringvalidator.OneOf(billingCredit, billingPostpaid, billingSubscription)},
	}
}

func acceptTermsAttribute() schema.BoolAttribute {
	return schema.BoolAttribute{
		Optional: true,
		MarkdownDescription: "Must be `true` to create: you accept the Faastic Terms of Service and ask for the service to " +
			"start at once, which ends the 14-day right of withdrawal. Not needed to import.",
	}
}

func billingTimeAttributes(a map[string]schema.Attribute) {
	a["paid_through"] = schema.StringAttribute{Computed: true, MarkdownDescription: "`subscription`: end of the last paid period (RFC 3339)."}
	a["cancel_at_period_end"] = schema.BoolAttribute{Computed: true, MarkdownDescription: "`subscription`: a cancellation is scheduled."}
}

// refuseSubscriptionDestroy is the plan-time refusal of destroying or
// replacing a subscription service.
func refuseSubscriptionDestroy(diags *diag.Diagnostics, kind, name, paidThrough string, replace bool) {
	until, summary, verb := "", "Subscription service cannot be destroyed", "destroys"
	if paidThrough != "" {
		until = " paid until " + paidThrough
	}
	if replace {
		summary, verb = "Subscription service cannot be replaced", "replaces"
	}
	diags.AddError(summary, fmt.Sprintf("%s %s is a subscription service%s; Terraform never %s it. Cancel it in the portal. "+
		"To stop managing it without cancelling, use a removed block with lifecycle { destroy = false } (Terraform 1.7+) or "+
		"terraform state rm; once it is cancelled and has ended, the next refresh drops it from the state.", kind, name, until, verb))
}

// checkCreateBilling validates billing and accept_terms of a new resource.
func checkCreateBilling(diags *diag.Diagnostics, billing types.String, acceptTerms types.Bool) {
	if billing.ValueString() == billingSubscription {
		diags.AddAttributeError(path.Root("billing"), "Terraform does not order subscriptions",
			"New services are created only on prepaid credit (billing = \"credit\") or, for vetted organizations, post-pay "+
				"(billing = \"postpaid\"). Order a subscription in the portal and import it.")
	}
	if !acceptTerms.IsUnknown() && !acceptTerms.ValueBool() {
		diags.AddAttributeError(path.Root("accept_terms"), "Terms of Service not accepted",
			"Set accept_terms = true to create: you accept the Faastic Terms of Service and ask for the service to start at once.")
	}
}

// addOrderError turns an ordering failure into a diagnostic, with the
// credit or post-pay wording of design/SPEC.md §4.
func addOrderError(diags *diag.Diagnostics, what, resourceType string, err error) {
	ae, ok := client.AsAPIError(err)
	if ok && ae.Status == http.StatusPaymentRequired {
		switch ae.Code {
		case client.CodeInsufficientCredit:
			bal, _ := ae.Details["balanceMicros"].(float64)
			short, _ := ae.Details["shortfallMicros"].(float64)
			cur, _ := ae.Details["currency"].(string)
			if cur == "" {
				cur = "EUR"
			}
			diags.AddError("Insufficient credit", fmt.Sprintf("Credit balance %s %.2f is short by %s %.2f for %s (24 hours of the service plus "+
				"anything charged at once). Top up in the portal and apply again.\n\n%s", cur, bal/1e6, cur, short/1e6, what, ae.Message))
			return
		case client.CodeLimitReached:
			diags.AddError("Post-pay limit reached", fmt.Sprintf("%s: %s\n\nThe organization's post-pay limit is set by Faastic; pay open "+
				"invoices or ask for a higher limit.", what, ae.Message))
			return
		}
	}
	addAPIError(diags, "order "+what, resourceType, err)
}

// waitProvisioned polls GET /services/{id}/status until the service is
// active, or fails when provisioning failed.
func waitProvisioned(ctx context.Context, pd *providerData, id string) error {
	return pd.client.Poll(ctx, client.PollOptions{Interval: pd.pollInterval, What: "service " + id + " to become active"},
		func(ctx context.Context) (bool, string, error) {
			st, err := pd.client.GetServiceStatus(ctx, id)
			if err != nil {
				return false, "", err
			}
			if st.Provisioning == "failed" {
				return false, "", &client.PermanentError{Msg: "provisioning failed; Faastic support has been notified. Destroy and recreate it, or open a ticket"}
			}
			return st.Service.Status == "active", st.Service.Status + "/" + st.Provisioning, nil
		})
}

// terminate ends a credit or post-pay service at once (DELETE
// /services/{id}, platform PR #131) and waits until it is terminated: the
// API answers 202 "terminating" and the service reaches "terminated"
// asynchronously. A repeated DELETE is safe (202 again, nothing twice).
func terminate(ctx context.Context, diags *diag.Diagnostics, pd *providerData, kind, id string) {
	t, err := pd.client.TerminateService(ctx, id)
	if client.IsNotFound(err) {
		// Either the service is gone, or this API has no DELETE route yet:
		// tell them apart by reading the service, so an old API never
		// leaves a running (and billed) service behind a "destroyed" state.
		if svc, gerr := pd.client.GetService(ctx, id); gerr == nil && svc.Status != "terminated" {
			diags.AddError("Termination not available", "This Faastic API cannot terminate a service immediately yet "+
				"(platform PR #131). Cancel it in the portal.")
		}
		return
	}
	if err != nil {
		if ae, ok := client.AsAPIError(err); ok {
			switch {
			case ae.HasCode(client.CodeSubscriptionService):
				diags.AddError("Subscription service cannot be destroyed", ae.Message+"\n\nCancel it in the portal, or remove it from "+
					"the configuration with a removed block (lifecycle { destroy = false }).")
				return
			case ae.HasCode(client.CodeDeleteProtected):
				diags.AddError("Delete protection is on", fmt.Sprintf("The %s %s has delete protection on. Set delete_protection = false, "+
					"apply, then destroy.\n\n%s", kind, id, ae.Message))
				return
			case ae.HasCode(client.CodeDomainNotDeletable):
				diags.AddError("Domains are not deleted", ae.Message)
				return
			case ae.Status == http.StatusMethodNotAllowed:
				diags.AddError("Termination not available", "This Faastic API cannot terminate a service immediately yet "+
					"(platform PR #131). Cancel it in the portal.")
				return
			}
		}
		addAPIError(diags, "terminate "+kind+" "+id, "", err)
		return
	}
	if t.Status == "terminated" {
		return
	}
	err = pd.client.Poll(ctx, client.PollOptions{Interval: pd.pollInterval, What: kind + " " + id + " to be terminated"},
		func(ctx context.Context) (bool, string, error) {
			svc, err := pd.client.GetService(ctx, id)
			if client.IsNotFound(err) {
				return true, "gone", nil
			}
			if err != nil {
				return false, "", err
			}
			return svc.Status == "terminated", svc.Status, nil
		})
	if err != nil {
		addAPIError(diags, "wait for "+kind+" "+id+" to be terminated", "", err)
	}
}

// resolveProduct finds a product of type typ by slug, id or exact name.
func resolveProduct(cat *client.Catalog, typ, ref string) (*client.Product, error) {
	var byName []*client.Product
	for i := range cat.Products {
		p := &cat.Products[i]
		if p.Type != typ {
			continue
		}
		if (p.Slug != "" && p.Slug == ref) || strings.EqualFold(p.ID, ref) {
			return p, nil
		}
		if p.Name == ref {
			byName = append(byName, p)
		}
	}
	switch len(byName) {
	case 1:
		return byName[0], nil
	case 0:
		return nil, fmt.Errorf("no %s product with slug, id or name %q in the catalog (see data.faastic_products)", typ, ref)
	}
	return nil, fmt.Errorf("%d %s products are named %q; use the slug or id", len(byName), typ, ref)
}

func resolveZone(cat *client.Catalog, ref string) (*client.Zone, error) {
	for i := range cat.Zones {
		if z := &cat.Zones[i]; z.Slug == ref || strings.EqualFold(z.ID, ref) {
			return z, nil
		}
	}
	return nil, fmt.Errorf("no location %q (see data.faastic_zones)", ref)
}

func resolveImage(cat *client.Catalog, ref, zoneID string) (*client.OSTemplate, error) {
	for i := range cat.OSTemplates {
		t := &cat.OSTemplates[i]
		if t.Slug != ref && !strings.EqualFold(t.ID, ref) {
			continue
		}
		for _, z := range t.ZoneIDs {
			if strings.EqualFold(z, zoneID) {
				return t, nil
			}
		}
		return nil, fmt.Errorf("image %q is not available in this location (see data.faastic_images)", ref)
	}
	return nil, fmt.Errorf("no image %q (see data.faastic_images)", ref)
}

// productIDUnlessSlug returns the product id to order with when the catalog
// has no slug for it; with a slug the order names the product by slug
// (platform PR #131), which stays valid across catalog re-imports.
func productIDUnlessSlug(p *client.Product) string {
	if p.Slug != "" {
		return ""
	}
	return p.ID
}
