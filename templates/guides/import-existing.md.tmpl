---
page_title: "Import your existing services"
subcategory: ""
description: |-
  Bring projects, DNS, networks and firewalls you created in the portal under Terraform.
---

# Import your existing services

Everything you created in the portal or through the API can be brought under Terraform without changing it.

## 1. Find the ids

The portal shows each object's UUID. With Terraform itself, the data sources find them by name:

```terraform
data "faastic_dns_zone" "example" {
  name = "example.com"
}

data "faastic_firewall" "web" {
  name = "web"
}

output "ids" {
  value = {
    zone     = data.faastic_dns_zone.example.id
    firewall = data.faastic_firewall.web.id
  }
}
```

## 2. Declare import blocks

| Type | Import id |
|---|---|
| `faastic_project` | `<project_uuid>` |
| `faastic_dns_zone` | `<zone_uuid>` |
| `faastic_dns_record` | `<zone_uuid>/<record_uuid>` |
| `faastic_private_network` | `<network_uuid>` |
| `faastic_private_network_attachment` | `<network_uuid>/<service_uuid>` |
| `faastic_firewall` | `<firewall_uuid>` |
| `faastic_firewall_attachment` | `<firewall_uuid>/<service_uuid>` |
| `faastic_domain_contact` | `<contact_uuid>` |
| `faastic_load_balancer_service` | `<load_balancer_uuid>/<listener_uuid>` |
| `faastic_load_balancer_target` | `<load_balancer_uuid>/<target_uuid>` |
| `faastic_load_balancer_certificate` | `<certificate_uuid>` |
| `faastic_server` | `<service_uuid>` |
| `faastic_domain` | `<service_uuid>` |
| `faastic_database` | `<service_uuid>` |
| `faastic_database_user` | `<service_uuid>/<user_name>` |
| `faastic_database_db` | `<service_uuid>/<database_name>` |
| `faastic_s3_storage` | `<service_uuid>` |
| `faastic_load_balancer` | `<service_uuid>` |
| `faastic_kubernetes_cluster` | `<service_uuid>` |
| `faastic_kubernetes_registry_token` | `<cluster_uuid>/<token_uuid>` |
| `faastic_hosting` | `<service_uuid>` |
| `faastic_hosting_website` | `<hosting_uuid>/<domain>` |
| `faastic_hosting_mail_domain` | `<hosting_uuid>/<domain>` |
| `faastic_hosting_mailbox` | `<hosting_uuid>/<domain>/<account>` |
| `faastic_hosting_database` | `<hosting_uuid>/<full_name>` |
| `faastic_hosting_cron_job` | `<hosting_uuid>/<job_number>` |

```terraform
import {
  to = faastic_dns_zone.example
  id = "<zone_uuid>"
}

import {
  to = faastic_dns_record.www
  id = "<zone_uuid>/<record_uuid>"
}

import {
  to = faastic_firewall_attachment.web1
  id = "<firewall_uuid>/<service_uuid>"
}
```

Servers, domains, databases, S3 storage and load balancers on a subscription are imported with `billing = "subscription"`. Terraform then manages their
settings but refuses to destroy or replace them. To stop managing one without cancelling it:

```terraform
removed {
  from = faastic_server.web
  lifecycle {
    destroy = false
  }
}
```

## 3. Generate the configuration

```shell
terraform plan -generate-config-out=imported.tf
```

Review `imported.tf`, move the blocks where they belong, and run `terraform plan` until it shows no changes. Then
`terraform apply` records the objects in the state; nothing is changed on Faastic.

## Subscription services

Servers, domains and other services you pay by subscription will be importable in a later release. Terraform will
manage their settings but never cancel or remove them: a destroy of a subscription service is refused, and a
`removed` block with `lifecycle { destroy = false }` stops managing one without touching it.
