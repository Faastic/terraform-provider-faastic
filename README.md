# terraform-provider-faastic

Terraform and OpenTofu provider for [Faastic](https://faastic.com) (`faastic/faastic`).

It manages projects, DNS, private networks, firewalls, servers, domains, managed databases and S3 storage, load
balancers, managed Kubernetes and shared hosting. Paid services are created on prepaid credit or post-pay and billed
per hour; services on a subscription can be imported and managed but are never destroyed by Terraform.

- [Provider documentation](docs/index.md) (also on the Terraform and OpenTofu registries)
- Guides: [import existing services](docs/guides/import-existing.md), [credit and post-pay](docs/guides/credit-and-postpay.md),
  [API token scopes](docs/guides/token-scopes.md), [Kubernetes](docs/guides/kubernetes.md)
- [Specification](design/SPEC.md) and [plan](design/PLAN.md)

## Install

Terraform 1.5+ or OpenTofu 1.6+:

```terraform
terraform {
  required_providers {
    faastic = {
      source  = "faastic/faastic"
      version = "~> 0.1"
    }
  }
}
```

`terraform init` (or `tofu init`) downloads it from the registry.

## Use

Create an organization API token in the portal (Settings → API tokens) and keep it in the environment:

```shell
export FAASTIC_TOKEN=fst_...
```

```terraform
provider "faastic" {}

data "faastic_project" "default" {
  default = true
}

resource "faastic_private_network" "backend" {
  name = "backend"
  cidr = "10.20.0.0/24"
}

resource "faastic_server" "web" {
  project_id   = data.faastic_project.default.id
  name         = "web-1"
  product      = "vps-s2"
  zone         = "be-ghe-1"
  image        = "ubuntu-24.04"
  billing      = "credit" # paid from the organization's prepaid balance, per hour
  accept_terms = true
}
```

```shell
terraform init
terraform apply
```

Bring what you already have under Terraform with `import` blocks; see the [import guide](docs/guides/import-existing.md).

## Develop

```shell
make build
make test       # downloads the pinned OpenTofu, runs everything against the in-memory mock API
make lint
make generate TERRAFORM=.bin/tofu-1.13.11/tofu   # regenerates docs/
UPDATE_SNAPSHOT=1 go test ./internal/provider/ -run '^TestSchemaSnapshot$'   # after a schema change
```

The unit tests never talk to a real Faastic API. Two kinds of tests do, both opt-in:

- **Contract**: `FAASTIC_CONTRACT_ENDPOINT=https://… go test ./internal/client/ -run TestContract` checks every
  route the provider calls (`internal/client/routes.go`) against that API's `/v1/openapi.json`. CI runs it when the
  `FAASTIC_ENDPOINT` secret is set.
- **Acceptance**: `TF_ACC=1 FAASTIC_TOKEN=… FAASTIC_ENDPOINT=<test stack> go test ./internal/provider/ -run '^TestAcc'`
  against a test organization (`FAASTIC_ACC_PAID=1` also runs the tests that spend credit). They refuse the
  production endpoint, name everything `tfacc-*`, and `go test ./internal/provider/ -sweep=all` removes leftovers.
  CI runs them nightly (`.github/workflows/acceptance.yml`).

## Release

GoReleaser builds a release from a `v*` tag on `main` (`.github/workflows/release.yml`), signs it with the GPG key
in the `release` environment, and both the Terraform Registry and the OpenTofu Registry pick it up. Set the version's
date in `CHANGELOG.md` in the commit you tag.

## License

[MPL-2.0](LICENSE)
