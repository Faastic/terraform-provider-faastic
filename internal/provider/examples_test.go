// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
	"github.com/Faastic/terraform-provider-faastic/internal/mockapi"
)

// examplesDir holds the .tf files the documentation renders as Example Usage.
const examplesDir = "../../examples"

// exampleSeeds create, through the API, what a data source example looks up.
var exampleSeeds = map[string]func(ctx context.Context, c *client.Client) error{
	"faastic_dns_zone": func(ctx context.Context, c *client.Client) error {
		_, err := c.CreateDNSZone(ctx, client.DNSZoneCreate{Name: mockapi.DomainName})
		return err
	},
	"faastic_private_network": func(ctx context.Context, c *client.Client) error {
		_, err := c.CreateNetwork(ctx, "backend", "10.20.0.0/24")
		return err
	},
	"faastic_firewall": func(ctx context.Context, c *client.Client) error {
		_, err := c.CreateFirewall(ctx, "web", nil)
		return err
	},
	"faastic_kubernetes_cluster": func(ctx context.Context, c *client.Client) error {
		res, err := c.CartCheckout(ctx, client.NewIdempotencyKey(), client.CartCheckoutInput{AcceptTerms: true, PayWith: "credit",
			Items: []client.CartItem{{Kind: "service", ProductSlug: "k8s-s", Period: "monthly", ZoneID: mockapi.ZoneID,
				Kubernetes: &client.K8sOrderInput{Name: "apps"}}}})
		if err != nil {
			return err
		}
		for i := 0; i < 3; i++ { // the mock activates the service on its second status read
			if _, err := c.GetServiceStatus(ctx, res.Services[0].ID); err != nil {
				return err
			}
		}
		return nil
	},
}

// TestExamples applies every resource example and reads every data source
// example against the mock API, then destroys. An example that no longer
// matches the schema, or that the mock API refuses, fails here before it
// reaches the documentation.
func TestExamples(t *testing.T) {
	for _, kind := range []string{"resources", "data-sources"} {
		file := "resource.tf"
		if kind == "data-sources" {
			file = "data-source.tf"
		}
		dirs, err := os.ReadDir(filepath.Join(examplesDir, kind))
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range dirs {
			name := d.Name()
			src, err := os.ReadFile(filepath.Join(examplesDir, kind, name, file))
			if err != nil {
				t.Fatalf("%s/%s: %v", kind, name, err)
			}
			if strings.Contains(string(src), "required_providers") {
				t.Fatalf("%s/%s: examples must not pin the provider source (the test harness overrides it)", kind, name)
			}
			t.Run(kind+"/"+name, func(t *testing.T) {
				m := withMock(t)
				if seed := exampleSeeds[name]; seed != nil && kind == "data-sources" {
					c, err := client.New(client.Config{Endpoint: m.URL, Token: mockapi.Token})
					if err != nil {
						t.Fatal(err)
					}
					c.SetOrganization(mockapi.OrgID)
					if err := seed(context.Background(), c); err != nil {
						t.Fatal(err)
					}
				}
				resource.UnitTest(t, resource.TestCase{
					ProtoV6ProviderFactories: testProtoV6ProviderFactories,
					Steps: []resource.TestStep{
						{Config: string(src)},
						// A second plan is empty: the example converges.
						{Config: string(src), PlanOnly: true},
					},
				})
			})
		}
	}
}

// Every resource has an example with both import forms, and every data
// source has an example.
func TestExamplesCoverEveryType(t *testing.T) {
	for name := range ImportIDForms {
		for _, f := range []string{"resource.tf", "import.sh", "import-by-string-id.tf"} {
			if _, err := os.Stat(filepath.Join(examplesDir, "resources", name, f)); err != nil {
				t.Errorf("missing examples/resources/%s/%s", name, f)
			}
		}
	}
	for _, f := range dataSourceFactories {
		var md datasource.MetadataResponse
		f().Metadata(context.Background(), datasource.MetadataRequest{ProviderTypeName: providerTypeName}, &md)
		if _, err := os.Stat(filepath.Join(examplesDir, "data-sources", md.TypeName, "data-source.tf")); err != nil {
			t.Errorf("missing examples/data-sources/%s/data-source.tf", md.TypeName)
		}
	}
}

// The import guide lists every import form of ImportIDForms.
func TestImportGuideListsEveryForm(t *testing.T) {
	raw, err := os.ReadFile("../../templates/guides/import-existing.md.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	for name, forms := range ImportIDForms {
		for _, f := range forms {
			if !strings.Contains(string(raw), "| `"+name+"` | `"+f+"` |") {
				t.Errorf("guide lacks %s %s", name, f)
			}
		}
	}
}
