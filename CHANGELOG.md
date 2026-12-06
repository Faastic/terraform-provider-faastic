## 0.1.0 (Unreleased)

The first release. Replace "(Unreleased)" with the release date in the commit you tag `v0.1.0`.

NOTES:

* Paid services are created only on prepaid credit or post-pay (`billing = "credit"` / `"postpaid"`, with
  `accept_terms = true`). Subscription services can be imported and managed, never destroyed or replaced.
* Needs the Faastic API with credit ordering, immediate termination and the routes of platform PRs #127-#131;
  Kubernetes needs platform PR #110.
* Terraform 1.5+ or OpenTofu 1.6+; the ephemeral kubeconfig needs Terraform 1.10+ or OpenTofu 1.11+.

FEATURES:

* Provider configuration: `token`, `endpoint`, `organization_id`, `max_retries` (`FAASTIC_TOKEN`, `FAASTIC_ENDPOINT`).
* New resources:
  * Account and networking: `faastic_project`, `faastic_dns_zone`, `faastic_dns_record`, `faastic_private_network`,
    `faastic_private_network_attachment`, `faastic_firewall`, `faastic_firewall_attachment`, `faastic_domain_contact`.
  * Servers and domains: `faastic_server`, `faastic_domain`.
  * Data services: `faastic_database`, `faastic_database_user`, `faastic_database_db`, `faastic_s3_storage`.
  * Load balancers: `faastic_load_balancer`, `faastic_load_balancer_service`, `faastic_load_balancer_target`,
    `faastic_load_balancer_certificate`.
  * Kubernetes: `faastic_kubernetes_cluster`, `faastic_kubernetes_registry_token`.
  * Shared hosting: `faastic_hosting`, `faastic_hosting_website`, `faastic_hosting_mail_domain`,
    `faastic_hosting_mailbox`, `faastic_hosting_database`, `faastic_hosting_cron_job`.
* New ephemeral resource: `faastic_kubernetes_kubeconfig`.
* New data sources: `faastic_projects`, `faastic_project`, `faastic_services`, `faastic_service`, `faastic_zones`,
  `faastic_zone`, `faastic_images`, `faastic_image`, `faastic_products`, `faastic_product`, `faastic_dns_zone`,
  `faastic_private_network`, `faastic_firewall`, `faastic_load_balancer`, `faastic_server_credentials`,
  `faastic_database_admin_credentials`, `faastic_database_connection`, `faastic_kubernetes_options`,
  `faastic_kubernetes_cluster`.
* Guides: importing existing services, credit and post-pay, API token scopes, Kubernetes with the `kubernetes` and
  `helm` providers.
