---
page_title: "Credit, post-pay and subscriptions"
subcategory: ""
description: |-
  How the provider creates, bills and destroys paid services.
---

# Credit, post-pay and subscriptions

Paid resources (`faastic_server`, `faastic_domain`, `faastic_database`, `faastic_s3_storage`,
`faastic_load_balancer`, `faastic_kubernetes_cluster`, `faastic_hosting`) have a `billing` argument.

| `billing` | Create | Billed | Destroy |
|---|---|---|---|
| `credit` | Immediately, paid from the organization's prepaid balance. | Per hour (monthly price ÷ 730, never more than the monthly price in a calendar month); domains in full at registration and renewal. | Terminates the service at once and deletes its data. |
| `postpaid` | Immediately, for organizations Faastic approved for post-pay, within their spending limit. | Same metering, invoiced on the 1st for the past month. | Terminates at once. |
| `subscription` | Never: subscriptions are ordered in the portal. | By invoice per period. | Refused. Cancel in the portal; it ends at the end of the paid period. |

Every create needs `accept_terms = true`: ordering accepts Faastic's Terms of Service.

## Not enough credit

A create on credit needs the balance to cover 24 hours of the service (domains: the full price). Otherwise the
apply fails before anything is created:

```
Error: Not enough credit
Not enough credit: this order needs 1.97 EUR (24 hours of its services plus anything charged at once), the balance is 0.50. Top up 1.47 or more.
```

Top up in the portal and apply again. On post-pay the equivalent error is `limit_reached`.

## Running out of credit

When the balance reaches zero, services keep running for a 24-hour grace period, are then suspended, and are
deleted after 90 days without a top-up. A top-up resumes suspended services. Terraform shows a suspended service
with `status = "suspended"`; it does not change it.

## Subscriptions in Terraform

Import a subscription service to manage its settings (labels, protection, firewall, DNS, …). Terraform never
destroys or replaces it: a plan that would is refused with the paid-through date. To stop managing one without
cancelling it, use a `removed` block:

```terraform
removed {
  from = faastic_server.legacy
  lifecycle {
    destroy = false
  }
}
```

`billing` cannot switch between `credit` and `subscription` from Terraform yet.

## Retries

Every order carries an `Idempotency-Key`. A create retried after a timeout returns the same order instead of
ordering twice.
