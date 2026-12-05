// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

// resourceAreas is the token area a resource or data source type needs, as
// the API's token policy classifies its routes. Printed when a token lacks it.
var resourceAreas = map[string]string{
	"faastic_project":                    "account (reading projects needs no area)",
	"faastic_dns_zone":                   "dns",
	"faastic_dns_record":                 "dns",
	"faastic_private_network":            "networks",
	"faastic_private_network_attachment": "networks",
	"faastic_firewall":                   "firewalls",
	"faastic_firewall_attachment":        "firewalls",
	"faastic_domain_contact":             "domains",
	"faastic_load_balancer_service":      "load_balancers",
	"faastic_load_balancer_target":       "load_balancers",
	"faastic_load_balancer_certificate":  "load_balancers",
	"faastic_server":                     "servers (ordering also needs billing)",
	"faastic_domain":                     "domains (ordering also needs billing)",
}

// addAPIError turns an error of the client into one diagnostic. op is a
// phrase such as "create firewall web"; resourceType selects the area hint
// of a 403.
func addAPIError(diags *diag.Diagnostics, op string, resourceType string, err error) {
	summary, detail := apiErrorDiagnostic(op, resourceType, err)
	diags.AddError(summary, detail)
}

// apiErrorDiagnostic is addAPIError without the side effect.
func apiErrorDiagnostic(op, resourceType string, err error) (summary, detail string) {
	if err == nil {
		return op + " failed", "unknown error"
	}
	var pt *client.PollTimeoutError
	ae, ok := client.AsAPIError(err)
	if !ok {
		switch {
		case errors.Is(err, context.Canceled):
			// Terraform cancels the provider's operations on Ctrl-C.
			return "Interrupted", fmt.Sprintf("The run was interrupted during %s: %s. The request may still have "+
				"reached the API; the next plan reads what changed.", op, err)
		case errors.As(err, &pt), errors.Is(err, context.DeadlineExceeded):
			return "Timed out", fmt.Sprintf("%s did not finish in time: %s. The next plan reads what changed.", op, err)
		}
		return "Faastic API unreachable", err.Error()
	}
	msg := ae.Message
	switch {
	case ae.Status == http.StatusUnauthorized:
		return "Faastic authentication failed", msg + "\n\nCheck `token` / `FAASTIC_TOKEN`: the token may be revoked " +
			"or expired, or the request may come from an IP address outside the token's allow-list."

	case ae.Status == http.StatusForbidden && len(ae.MissingAreas()) > 0:
		d := msg + "\n\nThe token lacks the area(s): " + strings.Join(ae.MissingAreas(), ", ") + "."
		if a := resourceAreas[resourceType]; a != "" {
			d += " " + resourceType + " needs the area " + a + "."
		}
		return "API token lacks an area", d + " Edit the token in the portal, or create one without area limits."

	case ae.Status == http.StatusForbidden && strings.Contains(msg, "limited to certain projects"):
		return "API token is restricted", msg + "\n\nThe token has a project or service limit that excludes this object."

	case ae.Status == http.StatusForbidden && readOnlyRe.MatchString(msg):
		return "Read-only API token", msg + "\n\nCreate a token with read and write access to apply changes."

	case ae.Status == http.StatusForbidden:
		return op + " refused", msg

	case ae.Status == http.StatusPaymentRequired && ae.Code == client.CodeInsufficientCredit:
		return "Insufficient credit", msg + "\n\nTop up the organization's credit in the portal and apply again."

	case ae.Status == http.StatusTooManyRequests:
		d := msg
		if ae.RetryAfter > 0 {
			d += fmt.Sprintf("\n\nRetry after %s. The provider does not wait for limits longer than 30 seconds.", ae.RetryAfter)
		}
		return "Rate limit reached", d

	case ae.Status == http.StatusConflict && strings.HasPrefix(op, "create ") && strings.Contains(strings.ToLower(msg), "already"):
		d := msg
		if forms := ImportIDForms[resourceType]; len(forms) > 0 {
			d += fmt.Sprintf("\n\nTo manage the existing object with Terraform, import it: terraform import %s.<name> <id>, "+
				"where <id> has the form %s.", resourceType, strings.Join(forms, " or "))
		}
		return "Resource already exists", d
	}

	d := fmt.Sprintf("%s (HTTP %d", msg, ae.Status)
	if ae.Code != "" {
		d += ", code " + ae.Code
	}
	return op + " failed", d + ")"
}

// A 409 of a create is "Resource already exists" only when the API says so:
// the API also answers 409 for limits and capacity ("no private network
// capacity left"), which an import cannot solve.

// readOnlyRe matches the API's refusal of a write with a read-only token.
var readOnlyRe = regexp.MustCompile(`(?i)read[- ]only`)
