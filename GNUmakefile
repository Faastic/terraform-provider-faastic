# Copyright (c) 2026 faastic bv
# SPDX-License-Identifier: MPL-2.0
#
# Adapted from hashicorp/terraform-provider-scaffolding-framework (MPL-2.0).

export GOWORK := off
TOFU_VERSION ?= 1.13.11
# SHA-256 of tofu_$(TOFU_VERSION)_<os>_<arch>.zip. Recorded when TOFU_VERSION is
# set and never fetched at build time: a checksum file from the same download
# origin detects corruption, not substitution. Changing TOFU_VERSION means
# replacing all four values.
TOFU_SHA256_linux_amd64  := 3bbd03884e96daa05e11c94ae3d785ba4506d945993c636868eb9b847e3298ba
TOFU_SHA256_linux_arm64  := 9ac9aba534832edfa9d667a818841374ec04c3355dd22d746fc3ca66a50f4c6a
TOFU_SHA256_darwin_amd64 := 52cb9745f7d2c0c60429afa2f775c5462345baed6888168c1df42b8ac32d873e
TOFU_SHA256_darwin_arm64 := 4566b9368d342ea4761705f2b617a05af78fac37970aa9e7b572bd5027c50449
OSARCH       := $(shell go env GOOS)_$(shell go env GOARCH)
BIN          := $(CURDIR)/.bin
TOFU         := $(BIN)/tofu-$(TOFU_VERSION)/tofu
TOFU_ZIP     := tofu_$(TOFU_VERSION)_$(OSARCH).zip
SHA256SUM    := $(shell command -v sha256sum >/dev/null 2>&1 && echo sha256sum || echo "shasum -a 256")

default: build
build:    ; go build ./...
install:  ; go install .
fmt:      ; gofmt -s -w -e .
lint:     ; golangci-lint run ./...
# The provider tests run OpenTofu against the in-memory mock API: they need the pinned binary.
test: tofu
	TF_ACC_TERRAFORM_PATH=$(TOFU) TF_ACC_PROVIDER_NAMESPACE=hashicorp TF_ACC_PROVIDER_HOST=registry.opentofu.org \
	FAASTIC_TF_POLL_INTERVAL=100ms go test -count=1 -timeout=300s ./...
tofu: $(TOFU)
$(TOFU):
	@test -n "$(TOFU_SHA256_$(OSARCH))" || { echo "no pinned SHA-256 for OpenTofu $(TOFU_VERSION) on $(OSARCH): add TOFU_SHA256_$(OSARCH) to the GNUmakefile"; exit 1; }
	mkdir -p $(dir $(TOFU))
	cd $(dir $(TOFU)) && curl -fsSLO https://github.com/opentofu/opentofu/releases/download/v$(TOFU_VERSION)/$(TOFU_ZIP) \
	  && echo "$(TOFU_SHA256_$(OSARCH))  $(TOFU_ZIP)" | $(SHA256SUM) --check - \
	  && unzip -o -q $(TOFU_ZIP) tofu
# Terraform or OpenTofu for `make generate`: the first of terraform and tofu on
# PATH, or the binary named with TERRAFORM=.
TERRAFORM ?= $(shell command -v terraform 2>/dev/null || command -v tofu 2>/dev/null)
DOCS_WORK := $(BIN)/docs-schema
# tfplugindocs reads the provider schema by running `terraform init` against a
# plugin directory it lays out for registry.terraform.io. OpenTofu searches
# registry.opentofu.org instead and does not find the provider there. With
# OpenTofu the schema is therefore exported here, through a dev_overrides CLI
# config, and handed to tfplugindocs with --providers-schema; tfplugindocs
# looks the schema up under the key "faastic", hence the rename. With
# Terraform, tfplugindocs runs it itself, through a `terraform` link to
# $(TERRAFORM) placed first on PATH. Nothing is downloaded: without Terraform or
# OpenTofu the target fails, where tfplugindocs would fetch the latest
# Terraform by itself.
generate:
	@test -n "$(TERRAFORM)" || { echo "neither terraform nor tofu on PATH; run make tofu and pass TERRAFORM=$(TOFU)"; exit 1; }
	@set -e; tf='$(TERRAFORM)'; \
	case $$tf in */*) tf=$$(cd "$$(dirname "$$tf")" && pwd)/$$(basename "$$tf") ;; *) tf=$$(command -v "$$tf" || true) ;; esac; \
	{ test -n "$$tf" && test -x "$$tf"; } || { echo "TERRAFORM=$(TERRAFORM) is not an executable"; exit 1; }; \
	rm -rf '$(DOCS_WORK)'; mkdir -p '$(DOCS_WORK)/plugin' '$(DOCS_WORK)/path'; \
	if "$$tf" version 2>/dev/null | head -n 1 | grep -q '^OpenTofu'; then \
	  echo "exporting the provider schema with OpenTofu ($$tf)"; \
	  go build -o '$(DOCS_WORK)/plugin/terraform-provider-faastic' .; \
	  printf 'provider_installation {\n  dev_overrides {\n    "registry.opentofu.org/hashicorp/faastic" = "%s"\n  }\n  direct {}\n}\n' '$(DOCS_WORK)/plugin' > '$(DOCS_WORK)/tofurc'; \
	  printf 'provider "faastic" {}\n' > '$(DOCS_WORK)/main.tf'; \
	  (cd '$(DOCS_WORK)' && TF_CLI_CONFIG_FILE='$(DOCS_WORK)/tofurc' "$$tf" providers schema -json) > '$(DOCS_WORK)/raw.json'; \
	  sed 's#"registry.opentofu.org/hashicorp/faastic"#"faastic"#' '$(DOCS_WORK)/raw.json' > '$(DOCS_WORK)/schema.json'; \
	  cd tools && go run github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs generate --provider-dir .. --provider-name faastic --providers-schema '$(DOCS_WORK)/schema.json'; \
	else \
	  ln -s "$$tf" '$(DOCS_WORK)/path/terraform'; \
	  cd tools && PATH='$(DOCS_WORK)/path':"$$PATH" go generate ./...; \
	fi
.PHONY: default build install fmt lint test tofu generate
