# terraform-provider-faastic

Terraform and OpenTofu provider for Faastic (`faastic/faastic`).

v0.1 (in progress) manages projects, DNS zones and records, private networks, firewalls, registry contacts and the
configuration of existing load balancers, and reads services, the catalog, zones and images. Billable services follow in later phases, created only on prepaid credit.

- [Provider documentation](docs/index.md) (generated)
- [Specification](design/SPEC.md)
- [Plan](design/PLAN.md)

## Develop

```shell
make build
make test       # downloads the pinned OpenTofu, runs everything against the in-memory mock API
make generate   # regenerates docs/ (TERRAFORM=.bin/tofu-1.13.11/tofu)
UPDATE_SNAPSHOT=1 go test ./internal/provider/ -run '^TestSchemaSnapshot$'   # after a schema change
```

Nothing in the test suite talks to a real Faastic API.
