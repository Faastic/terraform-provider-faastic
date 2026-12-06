---
page_title: "API token scopes"
subcategory: ""
description: |-
  Which token areas and roles each resource needs.
---

# API token scopes

Create an organization API token in the portal under Settings → API tokens. A token has:

- **Access**: read-only or read and write. A read-only token can `plan` but every `apply` that changes something
  is refused; the provider warns when it starts.
- **Areas** (optional): limit the token to parts of the API. Unrestricted tokens can do everything their creator's
  role allows.
- **Projects or services** (optional): limit the token to those.

| Resources | Area | Also |
|---|---|---|
| `faastic_project` | `account` | |
| `faastic_dns_zone`, `faastic_dns_record` | `dns` | |
| `faastic_private_network*` | `networks` | |
| `faastic_firewall*` | `firewalls` | |
| `faastic_domain_contact` | `domains` | |
| `faastic_server`, `faastic_server_credentials` | `servers` | `billing` to create |
| `faastic_domain` | `domains` | `billing` to register or transfer |
| `faastic_database*`, `faastic_s3_storage` | `databases` | `billing` to create |
| `faastic_load_balancer*` | `load_balancers` | `billing` to create a load balancer |
| `faastic_kubernetes_*` | `kubernetes` | `billing` to create a cluster or add paid nodes |
| `faastic_hosting*` | `hosting` | `billing` to create an account |

Reading projects, services and the catalog needs no area.

## Roles

A token acts with the role of the member who created it. Ordering on credit spends the organization's money and
needs the `billing` role or higher (owner, admin, billing). So do the sensitive hosting changes (passwords, forwards,
catch-all, cron jobs) and every hosting delete. A cluster kubeconfig with `role = "cluster-admin"` needs owner or
admin.

## Suggested tokens

- **CI that only plans**: read-only, no areas.
- **An application stack** (servers, networks, firewalls, DNS): read and write, areas `servers`, `networks`,
  `firewalls`, `dns`, `billing`, limited to the stack's project.
- **Kubernetes platform team**: read and write, areas `kubernetes`, `billing`.

Keep the token in `FAASTIC_TOKEN`, not in the configuration.
