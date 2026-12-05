// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/Faastic/terraform-provider-faastic/internal/mockapi"
)

// testProtoV6ProviderFactories instantiates the provider. Test
// configurations contain no required_providers block: the
// TF_ACC_PROVIDER_NAMESPACE / TF_ACC_PROVIDER_HOST override only works
// without an explicit source.
var testProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"faastic": providerserver.NewProtocol6WithError(New("test")()),
}

// withMock starts the mock API, points the provider at it through the
// environment and returns it. The resource tests run the pinned OpenTofu
// (make tofu); without it they skip rather than let the test harness
// download the latest Terraform.
func withMock(t *testing.T) *mockapi.Server {
	t.Helper()
	if os.Getenv("TF_ACC_TERRAFORM_PATH") == "" {
		matches, _ := filepath.Glob("../../.bin/tofu-*/tofu")
		if len(matches) == 0 {
			t.Skip("OpenTofu not found: run `make tofu`, or `make test`")
		}
		abs, _ := filepath.Abs(matches[len(matches)-1])
		t.Setenv("TF_ACC_TERRAFORM_PATH", abs)
	}
	// OpenTofu resolves the unqualified provider name under registry.opentofu.org/hashicorp.
	for k, v := range map[string]string{"TF_ACC_PROVIDER_NAMESPACE": "hashicorp", "TF_ACC_PROVIDER_HOST": "registry.opentofu.org"} {
		if os.Getenv(k) == "" {
			t.Setenv(k, v)
		}
	}
	m := mockapi.New()
	t.Cleanup(m.Close)
	t.Setenv(envToken, mockapi.Token)
	t.Setenv(envEndpoint, m.URL)
	return m
}
