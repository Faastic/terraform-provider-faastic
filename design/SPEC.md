# terraform-provider-faastic: specification

Status: draft, 2026-12-05. Plan and phasing: [PLAN.md](PLAN.md).

## 1. Purpose

Manage Faastic infrastructure as code with the Faastic public API (`/v1`, API tokens).

Two kinds of users, one provider:

| User | Can do |
|---|---|
| **Subscription customer** (fixed monthly/annual services, paid by invoice) | Import existing services and manage them: power, SSH keys, firewalls, networks, DNS, domains, database users, load balancer config, hosting config. Cannot create billable services; those are ordered in the portal. |
| **Credit customer** (prepaid balance) | Everything above, plus create and destroy billable services (servers, databases, S3, load balancers, domains, hosting) without an order or checkout. Billed from credit: services per hour, domains in full. |
| **Post-pay customer** (vetted, with a limit) | The same as a credit customer, but usage is invoiced on the 1st for the past month and charged automatically, within the limit the operator set. |

Managed Kubernetes ([platform PR #110](https://github.com/Faastic/platform/pull/110), not merged yet)
is covered in §5.7: the cluster is billable, its kubeconfigs and registry tokens are free.

Everything that costs nothing (DNS zones and records, private networks, firewalls, projects, users
and databases inside a managed database, hosting websites/mailboxes) works the same for both.

## 2. Principles

- **Thin over the public API.** Every resource maps to documented `/v1` routes. The provider has no
  backdoor and can never do more than the token can over HTTP (roles, token areas, project limits and
  IP allow-lists apply unchanged).
- **No surprise spending.** A plan never creates a billable service unless `billing = "credit"` is set
  explicitly. Creating a service on subscription is refused in the provider, with a pointer to the
  portal and to `terraform import`.
- **No surprise destruction.** Destroy honours the service's delete protection. Terraform never
  removes or cancels a subscription service: that is done in the portal.
- **Stable identifiers.** Users write slugs (`zone = "be-ghe-1"`, `image = "ubuntu-24.04"`,
  `product = "vps-s2"`), not UUIDs. State stores UUIDs.
- **Asynchronous by default.** Provisioning is a job on the platform; the provider polls until the
  service is `active` (or fails), within configurable timeouts.
- **Same conventions as `terraform-provider-bootload`:** Go, Terraform Plugin Framework,
  `terraform-plugin-framework-timeouts`, hand-written typed client, schema snapshot test, examples
  doubling as tests, goreleaser, Registry docs generated with tfplugindocs.

## 3. Provider configuration

```hcl
terraform {
  required_providers {
    faastic = { source = "faastic/faastic", version = "~> 0.1" }
  }
}

provider "faastic" {
  token    = var.faastic_token        # or FAASTIC_TOKEN
  endpoint = "https://api.faastic.com" # or FAASTIC_ENDPOINT; default production
}
```

| Attribute | Notes |
|---|---|
| `token` | Required, sensitive. `fst_…` API token. Env `FAASTIC_TOKEN`. |
| `endpoint` | Optional. Env `FAASTIC_ENDPOINT`. For a reseller brand's API host or a test stack. |
| `organization_id` | Computed from the token (`GET /v1/orgs/{orgId}/api-token`); a token is bound to one organization. Optional as an assertion: plan fails if the token belongs to another organization. |
| `max_retries` | Optional, default 3. Retries 429/502/503/504 with backoff, honours `Retry-After`. |

Every request sends `User-Agent: terraform-provider-faastic/<version> terraform/<version>`. Every
create that orders something sends an `Idempotency-Key` derived from the resource address and a
random nonce kept in private state, so a retried apply never orders twice.

### Token scope

The token needs `read_write` and the areas of the resources used (`servers`, `networks`, `firewalls`,
`dns`, `domains`, `databases`, `load_balancers`, `hosting`, `storage`, `kubernetes`). Scaling a cluster
above its plan's included nodes or raising its volume limit also needs `billing` (PR #110 enforces
this). Creating billable services also
needs the area that allows spending credit (see API prerequisite P5). A token limited to projects can
only create in those projects. The provider reports a missing area as a clear error naming it.

## 4. Billing model in the schema

Every billable resource has:

| Attribute | Type | Notes |
|---|---|---|
| `billing` | string, required on create | `credit`, `postpaid` or `subscription`. Create allowed only with `credit` or `postpaid` (the organization's mode; the API refuses the other): Terraform never orders on subscription. On an imported service it reflects reality. Credit and post-pay are the organization's mode and the API reports both as `credit`, so a read keeps whichever of the two is configured. Changing it switches billing (credit ↔ subscription, at the end of the paid period), not a replacement. |
| `period` | string | Only for `subscription` (`monthly`, `quarterly`, `semiannual`, `annual`). Read-only after import. |
| `paid_through` | string, computed | Subscription: end of the last paid period. |
| `cancel_at_period_end` | bool, computed | Subscription: a cancellation is scheduled. |
| `hourly_price` | number, computed | Credit: current price per hour excl. VAT (EUR). |
| `delete_protection` | bool, default false | Destroy fails while true. |

**Destroy semantics**

- `credit` / `postpaid`: the service is terminated now; hourly billing stops. Data is deleted.
  `DELETE /services/{id}` answers `202 terminating`; the provider polls `GET /services/{id}` until
  `terminated` (within the delete timeout). A repeated DELETE is safe. `409 conflict` is mapped by
  `details.reason`: `subscription_service`, `delete_protected`, `domain_not_deletable`. An API without
  the route (before platform PR #131) fails the destroy instead of dropping a running service from state.
- `subscription`: **refused.** The plan fails with "<name> is a subscription service paid until
  <date>; cancel it in the portal". To stop managing it without cancelling, use a `removed` block
  with `lifecycle { destroy = false }` (Terraform ≥ 1.7) or `terraform state rm`. Once cancelled in the
  portal and terminated, the next refresh drops it from state.

**Insufficient credit** on create: the API answers `402 insufficient_credit` with the shortfall; the
provider fails with "Credit balance €X is short by €Y for 24 hours of <product>. Top up at <portal>".
For post-pay the API answers `402 limit_reached` with the amount; the provider names the limit and
what is used of it.

## 5. Resources

Legend: **$** billable (credit create, subscription import), **·** free.

### 5.1 Organization-level

| Resource | | API | Notes |
|---|---|---|---|
| `faastic_project` | · | `/projects` CRUD | `name`, `description`. Every service lives in a project. |
| `faastic_dns_zone` | · | `/dns/zones` create/get/delete | `name`, `project_id`; computed `nameservers`, `dnssec` (enable via `dnssec = true`). |
| `faastic_dns_record` | · | `/dns/zones/{id}/records` CRUD | `zone_id`, `name`, `type`, `content`, `ttl`, `priority`. Import `zone_id/record_id`. |
| `faastic_private_network` | · | `/networks` create/get/rename/delete | `name` (renamed in place, `PATCH /networks/{nid}`), `cidr` (replaces), `zone`. |
| `faastic_private_network_attachment` | · | `/networks/{nid}/attach`, `/detach` | `network_id`, `service_id`, optional `address`; computed `nic`. |
| `faastic_firewall` | · | `/firewalls` CRUD | `name`, `rule { action, protocol, port, source, comment }` (ordered list). |
| `faastic_firewall_attachment` | · | `/firewalls/{fid}/apply`, `/remove` | `firewall_id`, `service_id`. Computed `last_synced_at`, `last_error`. |
| `faastic_domain_contact` | · | `/domain-contacts` create/list/delete | Registrant handle used by `faastic_domain`. Replace on change. |

### 5.2 Servers

`faastic_server` **$**: POST `/orders` (credit) / import; `/services/{id}/…` for day 2.

| Attribute | | Notes |
|---|---|---|
| `project_id` | required, replace | |
| `product` | required | Slug, id or exact name. On credit / post-pay a change applies in place via `POST /subscriptions/{id}/change-plan` (platform PR #136): hours so far at the old rate, the new rate from the next hour, resize queued; an upgrade needs 24 hours of the new rate (`402 insufficient_credit` / `limit_reached`). On a subscription it is refused at plan time (an upgrade needs a checkout). |
| `zone` | required, replace | Slug. |
| `image` | required | OS image slug. Change replaces the server (`/reinstall` keeps the same image). Recorded, not compared, after an import. |
| `name` | required | Display name (host name at create). Renamed in place via `PUT /services/{id}/name` (platform PR #136); the host name inside the machine is not changed. Read from the service view's `name`, not `label` ("Plan · name"). |
| `ssh_keys` | list of strings | Public keys; `PUT /services/{id}/ssh-keys`. |
| `power_state` | `running` / `stopped`, default `running` | `/services/{id}/power`. Stopped is billed at 20% of the hourly price. |
| `ipv6` | bool | `/services/{id}/ipv6`. |
| `reverse_dns` | string | Requested PTR of the IPv4. `POST /services/{id}/rdns` validates it, records it at once (`GET …/network` → `ptr`) and opens a support ticket; the same name again is a no-op (200). A direct update is impossible: the reverse zones are delegated by the IP range holder (P14). Read back from the recorded `ptr` (another spelling of the same name is no change); computed `reverse_dns_current`. |
| `labels` | map(string) | `PUT /services/{id}/labels`. |
| `rebuild_protection`, `delete_protection` | bool | `PATCH /services/{id}/protection`. |
| `billing`, `period` | | §4. |
| computed | | `id`, `status`, `ipv4_address`, `ipv6_address`, `private_addresses`, `specs` (vcpu, memory, disk), `hourly_price`, `paid_through`. |

The initial root password is never put in state. Use SSH keys; `faastic_server_credentials` (data
source, sensitive, explicit) exists for people who need it.

Snapshots and backups are operations, not desired state: out of scope (§8).

### 5.3 Managed data services

One API for every engine (`/services/{id}/data`, `service-data.ts`); S3 users are access keys and S3
databases are buckets, so `faastic_database_user` and `faastic_database_db` serve both.

| Resource | | API | Notes |
|---|---|---|---|
| `faastic_database` | **$** | `/orders` + `/services/{id}/data/…` | Product type `database`; the **engine comes with the product** (`spec.engine`: `postgres`, `mysql`, `valkey`), computed `engine`. `version` and `mode` (valkey) on create, a change replaces. `network_id`, `public_access` + `allowed_cidrs` (canonical CIDR) + `allow_any_source` (`PUT …/public-access`), `maintenance_day`/`maintenance_hour` (`PUT …/maintenance`), `backup_hour`/`backup_keep_daily` (`PUT …/backup-settings`), `parameters` map of strings (`PATCH …/parameters`, removed key → `null` = plan default), `storage_gb` increase-only in the plan's unit (`POST …/storage`), `restore_from_backup_id` (create only). Create waits for the service and then for the instance state `available`. Computed `host`, `port`, `private_address`, `public_address`, `admin_user`, `ca_certificate`, `engine_version`, `state`, `in_sync`, `apply_error`. |
| `faastic_database_user` | · | `/data/users` | `database_id`, `name`, `role` (template), `scope` (JSON, S3 bucket grants / Valkey key prefix); computed sensitive `password`, `access_key_id` (S3). Rotation: `password_version` (`POST …/users/{name}/rotate`). No update API: other changes replace. Import `<service_uuid>/<name>`, password unknown until rotated. |
| `faastic_database_db` | · | `/data/databases` | `database_id`, `name`; S3 quotas `max_size_gb`, `max_objects`. Every change replaces; destroy deletes the data. Ownership comes from user roles (the API has no `owner`). |
| `faastic_s3_storage` | **$** | `/orders` + `/services/{id}/data/…` | Product type `object_storage`. `network_id`, public access as above. Computed `host`, `port`, `region`, `ca_certificate`, admin `access_key_id` and sensitive `secret_access_key` (`GET …/instance-credentials`). |

Data sources: `faastic_database_admin_credentials` (sensitive, explicit) and `faastic_database_connection`
(host, port, ready-made URIs with `PASSWORD` as placeholder, CA bundle).

### 5.4 Load balancers

| Resource | | API | Notes |
|---|---|---|---|
| `faastic_load_balancer` | **$** | `/orders` + `/services/{id}/lb` | `product` (type `load_balancer`), `zone`, `name`, `algorithm` (`PATCH …/lb`), `private_network_id` (sent as `networkId` on the order, replace on change; platform PR #136), computed `private_address`. Computed `ipv4_address`, `in_sync`, `apply_error`. The order takes no private network (P18). Phase 3. |
| `faastic_load_balancer_service` | · | `POST/PATCH/DELETE /services/{id}/lb/services` | Listener: `protocol` (`http`, `https`, `tcp`), `listen_port`, `destination_port`, `http_redirect` (https only), `sticky_sessions`, `proxy_protocol`, `health_check { protocol, path, interval, timeout, retries, expect_status }`, `certificate_ids` (https). Phase 1b. |
| `faastic_load_balancer_target` | · | `POST/PATCH/DELETE /services/{id}/lb/targets` | `server_id` (one of your servers, same location, fixed IPv4) or `ip`; `weight` (1-256), `enabled`. Phase 1b. |
| `faastic_load_balancer_certificate` | · | `/lb-certificates` (organization-level, reusable on every load balancer) | `type = "managed"` (Let's Encrypt, `domains`) or `uploaded` (`certificate`, sensitive `private_key`). Only `name` changes in place. Phase 1b. |
| data `faastic_load_balancer` | | `GET /load-balancers`, `GET /services/{id}/lb` | By `id` or `name`: algorithm, IPv4, sync state, listeners (including Kubernetes-managed ones, marked), targets with health, plan limits. Phase 1b. |

**Applying.** The platform pushes every change to the appliance in the background and reports
`in_sync` / `apply_error` on the load balancer. The provider never calls `POST …/lb/apply`
(rate-limited to 10 a minute, and not needed); there is nothing to debounce. The data source shows
`in_sync` and `apply_error`.

**Kubernetes-managed listeners.** With platform PR #110 a cluster's load balancer also carries
listeners created from inside Kubernetes (`managed_by = "k8s:<namespace>/<service>/<port>"`). Kubernetes
is their source of truth. The provider shows them in the data source but never changes or deletes
them: importing one is refused, and a `faastic_load_balancer_service` whose listener turns out to be
managed fails its plan instead of fighting over it. (Since platform PR #136 the API also refuses edits to managed listeners with `409 managed_by_kubernetes`, which the provider reports the same way. Before that it did not refuse edits to managed
listeners yet: platform gap P12.)

### 5.5 Domains

`faastic_domain` **$**: register (credit, full price deducted) or transfer in (`auth_code`), or import.

| Attribute | Notes |
|---|---|
| `name` | required, replace |
| `registrant_contact_id` | create only: an owner change needs the portal (organization owner re-authenticates; API tokens are refused). |
| `admin_contact_id`, `tech_contact_id`, `billing_contact_id` | `PUT /domains/{id}/contacts` with a saved contact. Not read back (the API returns contact details, not the saved id). |
| `nameservers` | list; `PUT /domains/{id}/nameservers`. Mutually exclusive with `use_faastic_dns = true` (`/setup-dns`). |
| `transfer_lock`, `auto_renew` | `PUT /domains/{id}/lock`, `/autorenew`. `auto_renew` only for subscription domains (P15). |
| `years` | create only, default 1 |
| `auth_code` | create only, sensitive: transfer instead of register |
| computed | `expires_at`, `status`, `renewal_price` |

Destroy never deletes a domain at the registry: it removes it from state with a warning stating the
expiry date. A credit or post-pay domain keeps renewing until it is cancelled in the portal. Destroying a
subscription domain is refused like any subscription service (switching its auto-renew off would cancel it);
a `removed` block with `lifecycle { destroy = false }` stops managing it.

### 5.6 Shared hosting (as built in provider PR #8)

Ordered with `POST /hosting/order` (`domainMode: "existing"`, `payWith` credit or postpaid,
`productSlug`, `Idempotency-Key`); everything inside the account under
`/v1/orgs/{orgId}/services/{id}/hosting/…`. Registering the domain is `faastic_domain`'s job; the
provider never uses the register/transfer modes of the hosting order.

| Resource | | Notes |
|---|---|---|
| `faastic_hosting` | **$** | `product`, `domain` (replace), billing per §4; computed `username` (also the database prefix). `zone` is always null. The order creates the main domain's website and mail domain: import those. |
| `faastic_hosting_website` | · | `domain` (replace), `aliases` (set; `www.<domain>` is the server's and not listed), `php_version`, `proxy_template`, `lets_encrypt`, `force_ssl`, `hsts`; computed `ip_address`, `document_root`. Import `<hosting_uuid>/<domain>`. |
| `faastic_hosting_mail_domain` | · | `domain` (replace), `antispam`, `antivirus`, `dkim`, `reject_spam`, `catchall`, `rate_limit`; computed `dns_records` (name, type, value) to feed `faastic_dns_record`. |
| `faastic_hosting_mailbox` | · | `domain`, `account` (replace), sensitive `password` (write-only in the API: kept in state, drift not detected), `quota_mb`, `forwards` (set), `forward_only`, `autoreply`; computed `address`. Import `<hosting_uuid>/<domain>/<account>`. |
| `faastic_hosting_database` | · | `name`, `type` (`mysql`/`pgsql`, replace), `user`, sensitive `password`; computed `full_name`, `full_user` (prefixed), `host`. Import `<hosting_uuid>/<full_name>`. |
| `faastic_hosting_cron_job` | · | `minute` … `weekday` (default `*`), `command`, `suspended`. The API answers a create with every job, so the provider picks the new one (creates in one account are serialised). Import `<hosting_uuid>/<job_number>`. |

Role notes from the API: creating objects needs `member`; passwords, forwards, catch-all, cron jobs
and every delete need `billing` (owner/admin/billing).

Out of scope (actions or file content): backups and restores, file manager, app installs, own
certificates (key material), FTP and http-auth users, SSH keys, panel login, mail aliases.

### 5.7 Managed Kubernetes (platform PR #110)

API under `/v1/orgs/{orgId}/services/{id}/kubernetes`, token area `kubernetes`. Ordering goes through
the cart (`POST /cart/checkout`, a `service` item with a `kubernetes` field, `payWith` `credit` or
`postpaid`, `Idempotency-Key`), not `/orders`.

`faastic_kubernetes_cluster` **$** (as built in provider PR #7)

| Attribute | | Notes |
|---|---|---|
| `project_id`, `zone`, `product` | required, replace | `product`: the cluster plan's slug (`k8s-s`) or id. The plan fixes the node size (vCPU, RAM, disk), the included and maximum node count and the registry size: there is no separate `node_size`. |
| `name` | required | ≤ 40 characters. Renaming needs P17 (refused at plan time until then). |
| `version` | optional, computed | Default: the platform's default. Raising it upgrades in place (`POST …/upgrade`, only to a version in `upgradesAvailable`); lowering is refused at plan time. |
| `node_count` | optional, computed | `PUT …/kubernetes/nodes`, within the plan's range. Nodes above the included count are billed extra (credit: per hour, P3). |
| `hostname` | optional | `PUT …/kubernetes/hostname`; `endpoint` and the registry's public name follow. |
| `network_id` | optional, computed, replace | Existing private network; otherwise the cluster creates its own (deleted with it). |
| `api_access` | optional, computed | `anywhere` / `list` / `private`: `PUT …/api-access`. |
| `api_access_rules` | optional, computed | Map of CIDR to label (a map, not a list of objects, so an unset value stays "not managed" without plan noise). |
| `ingress`, `cert_manager` | optional, computed | Add-ons, changeable after create (`PATCH …/kubernetes`). |
| `maintenance_day`, `maintenance_hour`, `auto_upgrade` | optional, computed | `PATCH …/kubernetes`. |
| `volume_limit_gb`, `load_balancer_limit` | optional, computed | `PUT …/volume-limit`, `PUT …/load-balancer-limit`. |
| `app_backups` | optional object | Velero to the customer's own S3: `endpoint`, `bucket`, `region`, `prefix`, `access_key_id`, sensitive `secret_access_key` (kept in state; the API never returns it), `hour`, `keep_days`, `volumes`. Unset: off. |
| `billing`, `accept_terms`, `labels`, `delete_protection` | | §4. |
| computed | | `id`, `status`, `state`, `endpoint`, `ca_certificate`, `ipv4_address`, `ipv6_address`, `registry_hostname`, `registry_public_hostname`, `nodes` (name, role, state, address, version). |

Destroy terminates the service (`DELETE /services/{id}`, platform PR #131); the cluster's delete task
removes its VMs with their volumes and snapshots, its dedicated load balancers, its own network and its
DNS records. There are no destroy options (P16 resolved).

`faastic_kubernetes_registry_token` (free): `cluster_id`, `name`, `scope` (`pull` only: the API
refuses push tokens through an API token, they're created in the portal), `days`; computed `username`,
sensitive `password` (shown once by the API, so it lives in state; null after import), `expires_at`.
Every change replaces it; destroy revokes it. Import `<cluster_uuid>/<token_uuid>`.

`faastic_kubernetes_kubeconfig` (**ephemeral resource**, Terraform ≥ 1.10 / OpenTofu ≥ 1.11):
`cluster_id`, `role` (`cluster-admin` default, or `view`), `hours` (1-24, default 1), `name`. Returns
`kubeconfig`, `host`, `token`, `cluster_ca_certificate`, `expires_at`, never stored in state or plan.
`Close` revokes it (`DELETE …/kubeconfigs/{id}`); a failed revoke is a warning, the token expires
anyway. Designed to configure the `kubernetes` and `helm` providers in the same configuration. For
Terraform < 1.10 there is no fallback by design.

Data sources: `faastic_kubernetes_options` (plans with slug and node size, versions, default version),
`faastic_kubernetes_cluster` (by `id` or `name`: endpoint, CA, version, `upgrades_available`).

Out of scope (operations, or owned by Kubernetes itself): control-plane snapshots and restores, app
restores, node replacement, registry tag deletion, volumes and volume snapshots (created by claims,
owned by the cluster), retry of a failed task.

## 6. Data sources

| Data source | Purpose |
|---|---|
| `faastic_organization` | Name, id, credit `balance`, hourly `burn_rate`, `days_left`. |
| `faastic_products` / `faastic_product` | Catalog: slug, type, specs, monthly and hourly price, periods. Filter by `type`. |
| `faastic_zones` / `faastic_zone` | Locations a customer may use. |
| `faastic_images` / `faastic_image` | OS images per zone. |
| `faastic_project`, `faastic_projects` | Lookup by name. |
| `faastic_service`, `faastic_services` | Any service, filter by type/project/labels. |
| `faastic_dns_zone`, `faastic_domain`, `faastic_private_network`, `faastic_firewall` | Lookup existing by name. |
| `faastic_kubernetes_options` | Versions, node sizes, cluster plans per zone (`GET /kubernetes/options`). |
| `faastic_kubernetes_cluster` | Existing cluster by name or id. |
| `faastic_server_credentials`, `faastic_database_admin_credentials`, `faastic_database_connection` | Sensitive, explicit reads. |

## 7. Import

Every resource supports `terraform import` by UUID; child resources by `parent_id/child_id`
(`faastic_dns_record`: `zone_id/record_id`). A Terraform 1.5+ `import {}` block works the same.
`terraform plan -generate-config-out` produces config for an existing account: the onboarding path
for subscription customers.

## 8. Out of scope for v1

- Ordering on subscription, and cancelling or removing subscription services: portal only.
- Snapshots, backups, restores, reinstall-as-action, rescue mode, ISO mounting, console: operations,
  not desired state. They belong in the CLI or MCP.
- Per-server ad-hoc firewall rules (positional API); use `faastic_firewall` + attachment.
- Account-level settings (2FA, sessions, members, API tokens), billing documents, support tickets.
- AI API keys (possible later: `faastic_ai_key`).
- Kubernetes operations listed at the end of §5.7.
- Legacy storage (TrueNAS shares).

## 9. Errors, timeouts, drift

- API errors are typed (`{ error: { code, message, details } }`); the provider shows `message`, and the
  `code` in the diagnostic summary. Provider never prints tokens or secrets.
- Default timeouts: create 30 min (Kubernetes clusters, upgrades and scaling), 20 min (servers,
  databases), 10 min (other), update 10 min, delete 10 min;
  overridable per resource with `timeouts {}`.
- A service in `failed` provisioning: create fails, the resource is tainted (destroy on credit stops
  billing).
- Drift: read refreshes everything the API returns. A service suspended for an empty credit balance
  shows `status = "suspended"` and the plan warns ("credit used up since <date>; deleted after 90 days").
- 404 on read removes the resource from state.

## 10. Testing

- Unit: client against `httptest` fixtures; schema snapshot test; validators.
- Contract: CI fetches `/v1/openapi.json` from the test stack and fails when a route or field the
  provider uses disappears or changes type.
- Acceptance (`TF_ACC=1`): against a dedicated test organization on the test stack, on credit,
  with sweepers that delete anything named `tfacc-*`. Runs nightly and before each release.
- Examples in `examples/` are planned in CI against the mock API.

## 11. Release

- Published as `faastic/faastic` on the Terraform Registry and the OpenTofu Registry. GPG-signed
  goreleaser builds, semver, CHANGELOG.
- `0.x` until servers, networks, firewalls, DNS and domains are stable; `1.0` with databases and
  load balancers.
- Docs generated by tfplugindocs from schema descriptions + `examples/`, plus guides:
  "Import your existing services", "Run on credit", "Token scopes".
