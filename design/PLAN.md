# terraform-provider-faastic: plan

Status: draft, 2026-12-05. What the provider does: [SPEC.md](SPEC.md).

## 1. Dependencies on the platform

The provider is a thin client; these API changes in `Faastic/platform` come first or alongside.
Credit steps refer to `docs/billing/prepaid-credit.md` (platform PR #127 is step 1).

| # | Platform change | Needed for | Status |
|---|---|---|---|
| P1 | **Order on credit**: `payWith: "credit"` on `/orders`, `/hosting/order`, `/domains/order` and **cart checkout** (Kubernetes orders only through the cart); `402 insufficient_credit` with the shortfall; provisioning starts at once. | Creating any billable resource | Credit step 2 |
| P2 | **Idempotency-Key** on every ordering route (same key → same result, no second order). | Safe retries | Credit step 2 |
| P3 | **Hourly billing from credit**, including **add-ons**: Kubernetes nodes above the plan, volumes and volume snapshots per GB (PR #110 bills these as subscription add-ons today), extra IPs, storage. Same rule as services: monthly price ÷ 730 per hour, capped at the monthly price per calendar month. Stopped server = 20%. | Credit-paid services | Credit step 3 (scope widened by PR #110) |
| P4 | **Immediate termination** of a credit service by the customer: `DELETE /services/{id}` (today customers can only cancel at period end; immediate is admin-only). For Kubernetes with `deleteVolumes` / `deleteExtraLoadBalancers`. Refused for subscription services (`409`, the portal cancels those). | Destroy on credit | **Done in platform PR #131** (202 `terminating` → `terminated`; `409 conflict` with `details.reason` `subscription_service` / `delete_protected` / `domain_not_deletable`). Kubernetes `deleteVolumes` / `deleteExtraLoadBalancers` still open: see P16. |
| P5 | **Token area for spending credit** + optional per-token spending limit. | Least-privilege Terraform tokens | Credit step 7 |
| P6 | **Product slugs** (zones and OS images have them; products don't). Unique per brand, stable across renames. | `product = "vps-s2"` | **Done in platform PR #131** (catalog `slug`, `productSlug` on orders and service views). |
| P7 | **Update/read gaps**: rename a private network (`PATCH /networks/{nid}`), rename a service (`name`/host name), `GET` by id for networks and firewall templates (today list-only; the provider can filter, so optional). | Clean in-place updates | **Mostly done in platform PR #131**: `GET`/`PATCH /networks/{nid}`, `GET /firewalls/{fid}`, `GET /domain-contacts/{id}`. Still open: renaming a service (P17). |
| P8 | **Kubernetes settings after create**: `PATCH` for add-ons (ingress, cert-manager), maintenance window, auto-upgrade (in PR #110's spec, not in its as-built routes). | `addons` updatable in place | **Done in PR #110 as built**: `PATCH …/kubernetes` takes `autoUpgrade`, `maintenance` and `addons`. |
| P9 | **Billing switch** credit ↔ subscription per service (`PATCH /subscriptions/{id}/billing-mode` with `credit`). | Changing `billing` in place | Credit "switching" |
| P10 | **`GET /credit`**: balance, hourly burn rate, days left. | `faastic_organization` data source, plan warnings | Credit step 7 |
| P11 | **OpenAPI completeness**: response schemas for every route the provider uses (several are `additionalProperties: true`), published at `/v1/openapi.json`. | Contract tests | Ongoing |
| P12 | **Refuse customer edits of Kubernetes-managed listeners** (`lb_services.managed_by`, PR #110) in `PATCH`/`DELETE …/lb/services/{sid}`, so only Kubernetes changes them. | Defence in depth for Phase 1b | **Built in platform PR #136** (generic guard, `409 managed_by_kubernetes`; #110 sets `managed_by`). The provider maps the 409 to the managed-listener error. |
| P13 | **Plan change on credit**: `change-plan` refuses `billingMode = credit` ("not available yet"); on a subscription an upgrade needs a checkout. | `faastic_server.product` in place | **Built in platform PR #136**: on credit/post-pay `change-plan` applies at once. The provider changes `product` in place (server, database, S3, load balancer); on a subscription it still refuses. |
| P14 | **Reverse DNS API**: `POST /services/{id}/rdns` opens a support ticket; a direct, idempotent PTR update would make `reverse_dns` converge. | `reverse_dns` | **Request only, by design (platform PR #136)**: the reverse zones are delegated by the IP range holder, so no direct update. The request is validated, recorded at once (`GET …/network` → `ptr`) and idempotent; the provider reads it back, so no perpetual diff. |
| P15 | **`PUT /domains/{id}/autorenew` on a credit domain** writes `billingMode = manual/auto` over `credit` (PR #128): it must refuse, or keep credit. The provider never calls it for credit domains. | Correct renewals of credit domains | Bug in PR #128 |
| P16 | **Kubernetes termination options**: `DELETE /services/{id}` (PR #131) takes no body; a cluster needs `deleteVolumes` / `deleteExtraLoadBalancers` (or a documented default) before Terraform can destroy one. | Destroy of `faastic_kubernetes_cluster` | **Resolved without a change**: PR #110's terminate hook queues the cluster's `delete` task, which removes the VMs (and the volumes and snapshots on them), the dedicated load balancers, the cluster's own private network and DNS records. No options are needed; the provider documents that everything goes. |
| P18 | **Load balancer on a private network**: `/orders` takes `networkId` for databases and S3 only. | `faastic_load_balancer.network_id` | **Built in platform PR #136**. `faastic_load_balancer.private_network_id` (replace on change) + `private_address`. |
| P19 | **Data instance read for every role and state**: the provider reads `GET …/data` after `GET /services/{id}`; a terminated instance answers `400 "has been deleted"` instead of `404`, which the provider has to match on its message. A `404` (or a `state`) would be cleaner. | Robust refresh of users and databases | New, small |
| P17 | **Rename a service** (`label` / host name) by the customer. | `faastic_server.name` and other `name`s in place | **Built in platform PR #136** (`PUT …/services/{id}/name`; service views carry `name`). Renamed in place: server, database, S3, load balancer. Hosting and domains are named by their domain; a cluster keeps its name. |
| P20 | **Hosting passwords are write-only**: mailboxes and databases never return a password or a hash, so a password changed in the portal is invisible to Terraform. A `passwordChangedAt` (or a hash) on the mailbox and database reads would let the provider show drift. | Drift on `faastic_hosting_mailbox` / `faastic_hosting_database` passwords | New, small |
| P21 | **`GET /v1/api-token` in the public OpenAPI document**: the route is served (the provider's token check uses it) but `publicSpec` leaves it out of `/v1/openapi.json`, so the contract test lists it as a known exception. | A complete contract test | New, small |

PR #110 (managed Kubernetes) must be merged before phase 4. Its API conventions already fit:
`/services/{id}/kubernetes`, token area `kubernetes`, token-minted kubeconfigs ≤ 24 h, no re-auth for
tokens, `billing` area required for paid scale-ups.

## 2. Phases

Each phase ends with a tagged release, docs and acceptance tests green.

### Phase 0: skeleton (no platform dependency)
- Repo layout copied from `terraform-provider-bootload`: Plugin Framework, `internal/client`,
  `internal/provider`, goreleaser, GPG signing, tfplugindocs, CI (lint, unit, schema snapshot).
- Provider config, auth (`/api-token` whoami), retries, User-Agent, error mapping, polling helper.
- Mock API for unit tests and examples.
- Register the namespace `faastic` on the Terraform Registry and the OpenTofu Registry.

### Phase 1: free resources, usable by everyone (no platform dependency) → `v0.1.0`
- `faastic_project`, `faastic_dns_zone`, `faastic_dns_record`, `faastic_private_network`,
  `faastic_private_network_attachment`, `faastic_firewall`, `faastic_firewall_attachment`,
  `faastic_domain_contact`.
- Data sources: projects, services, zones, images, products, DNS zones, networks, firewalls.
- Import for all of them; "Import your existing services" guide.

### Phase 1b: load balancer configuration on existing load balancers (no platform dependency) → `v0.1.1`
- `faastic_load_balancer_service`, `faastic_load_balancer_target`, `faastic_load_balancer_certificate`,
  data source `faastic_load_balancer`.
- Works on any load balancer the organization already has, including ones on a subscription: they
  cost nothing. Creating the load balancer itself stays in Phase 3.
- Listeners created by Kubernetes (platform PR #110) are shown, never changed.

### Phase 2: servers and domains → `v0.2.0` (needs P1, P2, P3, P4, P6; P5 recommended)
- `faastic_server`: import + day-2 for every server (power, SSH keys, IPv6, labels, protection, reverse DNS
  request); create on credit or post-pay (P1, P2), destroy = immediate termination (P4). Name and plan
  change in place on credit / post-pay since platform PR #136 (P17, P13); a subscription's plan stays a portal
  action.
- `faastic_domain`: import + day-2 (nameservers, Faastic DNS, transfer lock, auto-renew for subscription
  domains, admin/tech/billing contacts); register/transfer on credit or post-pay. Destroy never deletes.
- `faastic_server_credentials` (data, sensitive).
- Deferred: `faastic_organization` (needs P10), guide "Run on credit".

### Phase 3: data services and load balancers → `v0.3.0` (built, provider PR #6)
- `faastic_database`, `faastic_database_user`, `faastic_database_db`, `faastic_s3_storage`; data sources
  `faastic_database_admin_credentials`, `faastic_database_connection`.
- `faastic_load_balancer` (create on credit or post-pay, import, algorithm). Its listeners, targets and
  certificates are already in Phase 1b.
- Shared base for billable services (`billable_service.go`): order, wait, read, labels/protection,
  subscription-safe destroy. P18 built (platform PR #136). Open: P19.

### Phase 4: Kubernetes → `v0.4.0` (built, provider PR #7; needs platform PR #110 merged, cart on credit from PR #128, P3 add-ons)
- `faastic_kubernetes_cluster` (ordered through `POST /cart/checkout` with a `kubernetes` item, on credit
  or post-pay; version upgrades, node count, hostname, API access, add-ons, maintenance, auto-upgrade,
  volume and load balancer limits, app backups), `faastic_kubernetes_registry_token` (pull only through
  an API token), ephemeral `faastic_kubernetes_kubeconfig` (revoked on close), data sources
  `faastic_kubernetes_options`, `faastic_kubernetes_cluster`.
- Example: cluster + `kubernetes`/`helm` providers configured from the ephemeral kubeconfig in one
  configuration.
- Open: hourly billing of extra nodes and volumes on credit (P3). A cluster keeps its name (not renamed in place).

### Phase 5: shared hosting → `v0.5.0` (built, provider PR #8)
- `faastic_hosting` (ordered on credit or post-pay via `/hosting/order` for an existing domain) and
  its websites, mail domains, mailboxes, databases, cron jobs.
- Open: P20 (a password check endpoint or hash for mailboxes and databases, so drift is visible).

### Release `v0.1.0` (prepared in provider PR #9)
- The first public release carries phases 1-5 together (the per-phase version numbers above were
  milestones, never tagged).
- Release workflow (tag `v*` on `main`, GoReleaser, GPG-signed SHA256SUMS, registry manifest),
  contract test against the test stack's OpenAPI (secret `FAASTIC_ENDPOINT`), nightly acceptance tests
  with sweepers (environment `acceptance`), guides.
- Owner steps before tagging: register `faastic/faastic` on registry.terraform.io and
  search.opentofu.org, add the GPG public key there and the private key and passphrase as
  `GPG_PRIVATE_KEY` / `PASSPHRASE` in the `release` environment, create the test organization's token
  and the `FAASTIC_ENDPOINT` / `FAASTIC_TOKEN` secrets.

### `v1.0.0`
- After phases 1-4 have run in production for a while without schema changes. Breaking changes after
  1.0 only in a major version.

## 3. Testing and release

- Unit tests and the schema snapshot on every push.
- Contract test against the test stack's `/v1/openapi.json` (P11) on every push.
- Acceptance tests nightly against a dedicated test organization on credit, `tfacc-*` names, sweepers.
  Kubernetes acceptance tests only on release branches (slow, costly).
- Releases by tag: goreleaser, signed, Registry webhook.

## 4. Decisions (2026-12-05)

1. **Only credit creates.** Terraform never orders on subscription.
2. **Subscription services can't be removed or cancelled from Terraform.** Destroy is refused; the
   portal cancels them. A `removed` block with `destroy = false` stops managing one.
3. **Kubernetes add-ons on credit** (extra nodes, volumes, volume snapshots) are billed per hour at the
   monthly price ÷ 730, capped at the monthly price per calendar month, like services.
4. **Published as `faastic/faastic`** on the Terraform Registry and the OpenTofu Registry.

## 5. Open questions

1. **Reseller brands**: one provider for all brands (`endpoint` per brand), or brand-specific
   providers? Proposed: one provider.

### Platform PR #136 (adopted in provider PR #11)
- Names: the provider reads the service view's `name` (its own name), not `label` ("Plan · name").
- Rename in place (P17), plan change in place on credit / post-pay (P13), load balancer on a private
  network (P18), managed listeners refused by the API (P12), reverse DNS as a recorded request (P14).
- Post-pay customers get a `postpaid_limit_warning` email at 80 % and 100 % of their limit (platform side, no
  provider change); over the limit an order or upgrade fails with `402 limit_reached`.
