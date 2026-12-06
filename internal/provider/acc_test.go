// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

// Acceptance tests against a real Faastic API (a test stack and a dedicated
// test organization), and the sweepers that clean up after them.
//
//	TF_ACC=1 FAASTIC_TOKEN=fst_… FAASTIC_ENDPOINT=https://api.test-stack… \
//	  go test ./internal/provider/ -run '^TestAcc' -timeout 60m
//	FAASTIC_ACC_PAID=1 …                 # also the tests that spend credit
//	go test ./internal/provider/ -sweep=all   # delete leftovers named tfacc-*
//
// Without TF_ACC and FAASTIC_TOKEN every TestAcc* test skips; the unit tests
// (mock API) are not affected. Everything an acceptance test creates is named
// tfacc-<random>, which is what the sweepers delete.

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
)

const accPrefix = "tfacc-"

func TestMain(m *testing.M) {
	resource.TestMain(m) // adds -sweep
}

// accPreCheck skips unless an acceptance run is configured. It refuses to
// run against the default (production) endpoint: set FAASTIC_ENDPOINT.
func accPreCheck(t *testing.T, paid bool) {
	t.Helper()
	if os.Getenv("TF_ACC") == "" || os.Getenv(envToken) == "" {
		t.Skip("acceptance test: set TF_ACC=1, FAASTIC_TOKEN and FAASTIC_ENDPOINT")
	}
	if ep := os.Getenv(envEndpoint); ep == "" || strings.Contains(ep, "://api.faastic.com") {
		t.Fatal("acceptance tests run against a test stack only: set FAASTIC_ENDPOINT to it")
	}
	if paid && os.Getenv("FAASTIC_ACC_PAID") != "1" {
		t.Skip("spends credit: set FAASTIC_ACC_PAID=1")
	}
}

func accName() string { return accPrefix + acctest.RandString(8) }

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func TestAccFreeResources(t *testing.T) {
	accPreCheck(t, false)
	name := accName()
	cfg := func(rule string) string {
		return fmt.Sprintf(`
resource "faastic_project" "p" {
  name = %[1]q
}
resource "faastic_private_network" "n" {
  name = %[1]q
  cidr = "10.231.0.0/24"
}
resource "faastic_firewall" "f" {
  name = %[1]q
  rules = [{ action = "ACCEPT", protocol = "tcp", port = %[2]q }]
}
`, name, rule)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg("443"), Check: resource.TestCheckResourceAttr("faastic_private_network.n", "name", name)},
			{Config: cfg("8443")},
			{ResourceName: "faastic_private_network.n", ImportState: true, ImportStateVerify: true},
		},
	})
}

func TestAccServerOnCredit(t *testing.T) {
	accPreCheck(t, true)
	name := accName()
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
data "faastic_project" "default" {
  default = true
}
resource "faastic_server" "s" {
  project_id   = data.faastic_project.default.id
  name         = %q
  product      = %q
  zone         = %q
  image        = %q
  billing      = "credit"
  accept_terms = true
  labels       = { purpose = "tfacc" }
}`, name, envOr("FAASTIC_ACC_SERVER_PRODUCT", "vps-s2"), envOr("FAASTIC_ACC_ZONE", "be-ghe-1"), envOr("FAASTIC_ACC_IMAGE", "ubuntu-24.04")),
			Check: resource.TestCheckResourceAttr("faastic_server.s", "billing", "credit"),
		}},
	})
}

/* ───────────── sweepers ───────────── */

func init() {
	resource.AddTestSweepers("faastic_services", &resource.Sweeper{Name: "faastic_services", F: sweepServices})
	resource.AddTestSweepers("faastic_firewall", &resource.Sweeper{Name: "faastic_firewall", F: sweepFirewalls, Dependencies: []string{"faastic_services"}})
	resource.AddTestSweepers("faastic_private_network", &resource.Sweeper{Name: "faastic_private_network", F: sweepNetworks, Dependencies: []string{"faastic_services"}})
	resource.AddTestSweepers("faastic_project", &resource.Sweeper{Name: "faastic_project", F: sweepProjects,
		Dependencies: []string{"faastic_services", "faastic_firewall", "faastic_private_network"}})
}

// sweepClient is a client for the sweepers, refusing production.
func sweepClient() (*client.Client, error) {
	ep := os.Getenv(envEndpoint)
	if os.Getenv(envToken) == "" || ep == "" || strings.Contains(ep, "://api.faastic.com") {
		return nil, fmt.Errorf("sweepers need FAASTIC_TOKEN and a test-stack FAASTIC_ENDPOINT")
	}
	c, err := client.New(client.Config{Endpoint: ep, Token: os.Getenv(envToken)})
	if err != nil {
		return nil, err
	}
	info, err := c.WhoAmI(context.Background())
	if err != nil {
		return nil, err
	}
	c.SetOrganization(info.OrganizationID)
	return c, nil
}

// sweepServices terminates credit and post-pay services labelled tfacc-*;
// subscription services are never touched.
func sweepServices(string) error {
	c, err := sweepClient()
	if err != nil {
		return err
	}
	ctx := context.Background()
	list, err := c.ListServices(ctx)
	if err != nil {
		return err
	}
	for _, s := range list {
		if !strings.HasPrefix(s.Label, accPrefix) || s.Status == "terminated" || (s.BillingMode != "credit" && s.BillingMode != "postpaid") {
			continue
		}
		if _, err := c.TerminateService(ctx, s.ID); err != nil {
			return fmt.Errorf("terminate %s (%s): %w", s.Label, s.ID, err)
		}
	}
	return nil
}

func sweepFirewalls(string) error {
	c, err := sweepClient()
	if err != nil {
		return err
	}
	list, err := c.ListFirewalls(context.Background())
	if err != nil {
		return err
	}
	for _, f := range list {
		if strings.HasPrefix(f.Name, accPrefix) {
			if err := c.DeleteFirewall(context.Background(), f.ID); err != nil && !client.IsNotFound(err) {
				return err
			}
		}
	}
	return nil
}

func sweepNetworks(string) error {
	c, err := sweepClient()
	if err != nil {
		return err
	}
	list, err := c.ListNetworks(context.Background())
	if err != nil {
		return err
	}
	for _, n := range list {
		if strings.HasPrefix(n.Name, accPrefix) {
			if err := c.DeleteNetwork(context.Background(), n.ID); err != nil && !client.IsNotFound(err) {
				return err
			}
		}
	}
	return nil
}

func sweepProjects(string) error {
	c, err := sweepClient()
	if err != nil {
		return err
	}
	list, err := c.ListProjects(context.Background())
	if err != nil {
		return err
	}
	for _, p := range list {
		if strings.HasPrefix(p.Name, accPrefix) {
			if err := c.DeleteProject(context.Background(), p.ID); err != nil && !client.IsNotFound(err) {
				return err
			}
		}
	}
	return nil
}
