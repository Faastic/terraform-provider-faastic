// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

// ImportIDForms lists the accepted import ids per resource type. Frozen:
// changing a form breaks existing import blocks, so it is a major version.
// The parsers' error messages, the schema snapshot and the docs all use this
// table.
var ImportIDForms = map[string][]string{
	"faastic_project":                    {"<project_uuid>"},
	"faastic_dns_zone":                   {"<zone_uuid>"},
	"faastic_dns_record":                 {"<zone_uuid>/<record_uuid>"},
	"faastic_private_network":            {"<network_uuid>"},
	"faastic_private_network_attachment": {"<network_uuid>/<service_uuid>"},
	"faastic_firewall":                   {"<firewall_uuid>"},
	"faastic_firewall_attachment":        {"<firewall_uuid>/<service_uuid>"},
	"faastic_domain_contact":             {"<contact_uuid>"},
	"faastic_load_balancer_service":      {"<load_balancer_uuid>/<listener_uuid>"},
	"faastic_load_balancer_target":       {"<load_balancer_uuid>/<target_uuid>"},
	"faastic_load_balancer_certificate":  {"<certificate_uuid>"},
	"faastic_server":                     {"<service_uuid>"},
	"faastic_domain":                     {"<service_uuid>"},
	"faastic_database":                   {"<service_uuid>"},
	"faastic_database_user":              {"<service_uuid>/<user_name>"},
	"faastic_database_db":                {"<service_uuid>/<database_name>"},
	"faastic_s3_storage":                 {"<service_uuid>"},
	"faastic_load_balancer":              {"<service_uuid>"},
	"faastic_kubernetes_cluster":         {"<service_uuid>"},
	"faastic_kubernetes_registry_token":  {"<cluster_uuid>/<token_uuid>"},
	"faastic_hosting":                    {"<service_uuid>"},
	"faastic_hosting_website":            {"<hosting_uuid>/<domain>"},
	"faastic_hosting_mail_domain":        {"<hosting_uuid>/<domain>"},
	"faastic_hosting_mailbox":            {"<hosting_uuid>/<domain>/<account>"},
	"faastic_hosting_database":           {"<hosting_uuid>/<full_name>"},
	"faastic_hosting_cron_job":           {"<hosting_uuid>/<job_number>"},
}

// parseImportID splits id into n UUID parts separated by "/" and lower-cases
// them. The error is rendered as "Invalid import ID" with the accepted forms.
func parseImportID(resourceType, id string, n int) ([]string, error) {
	parts := strings.Split(strings.TrimSpace(id), "/")
	if len(parts) != n {
		return nil, fmt.Errorf("expected %d part(s) separated by /, got %d", n, len(parts))
	}
	for i, p := range parts {
		if !client.IsUUID(p) {
			return nil, fmt.Errorf("part %d (%q) is not a UUID", i+1, p)
		}
		parts[i] = strings.ToLower(p)
	}
	return parts, nil
}

// addImportIDError adds the "Invalid import ID" error with the accepted forms.
func addImportIDError(diags *diag.Diagnostics, resourceType, id string, err error) {
	var b strings.Builder
	fmt.Fprintf(&b, "%q is not an import ID of %s (%s). Accepted form:\n", id, resourceType, err)
	for _, f := range ImportIDForms[resourceType] {
		b.WriteString("\n  " + f)
	}
	diags.AddError("Invalid import ID", b.String())
}
