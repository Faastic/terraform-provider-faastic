// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/Faastic/terraform-provider-faastic/internal/mockapi"
)

const sshKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITestKey test@example"

func serverConfig(extra string) string {
	return `
resource "faastic_server" "s" {
  project_id   = "` + mockapi.DefaultProjectID + `"
  name         = "app-1.example.com"
  product      = "vps-s2"
  zone         = "be-ghe-1"
  image        = "ubuntu-24.04"
  billing      = "credit"
  accept_terms = true
` + extra + `
}`
}

func checkCount(m *mockapi.Server, key string, want int) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if n := m.Count(key); n != want {
			return fmt.Errorf("%s requested %d times, want %d", key, n, want)
		}
		return nil
	}
}

func TestServerOnCredit(t *testing.T) {
	m := withMock(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if n := m.ServiceCount("vps"); n != 2 {
				return fmt.Errorf("%d servers left after destroy, want the 2 seeded ones", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: serverConfig(`  ssh_keys = ["` + sshKey + `"]
  labels   = { role = "app" }
  ipv6     = true`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_server.s", "status", "active"),
					resource.TestCheckResourceAttr("faastic_server.s", "billing", "credit"),
					resource.TestCheckResourceAttr("faastic_server.s", "product_id", mockapi.ProductID),
					resource.TestCheckResourceAttr("faastic_server.s", "power_state", "running"),
					resource.TestCheckResourceAttr("faastic_server.s", "ipv6_address", "2001:db8:1:5::1"),
					resource.TestCheckResourceAttrSet("faastic_server.s", "ipv4_address"),
					resource.TestCheckResourceAttr("faastic_server.s", "ssh_keys.0", sshKey),
					resource.TestCheckResourceAttr("faastic_server.s", "labels.role", "app"),
					resource.TestCheckNoResourceAttr("faastic_server.s", "paid_through"),
					checkCount(m, "POST orders", 1),
					func(*terraform.State) error {
						b := m.LastBody("POST orders")
						if b["productSlug"] != "vps-s2" || b["productId"] != nil {
							return fmt.Errorf("order named the product as %v / %v, want productSlug vps-s2 only", b["productSlug"], b["productId"])
						}
						return nil
					},
				),
			},
			{
				// Day 2: stop, other keys and labels, IPv6 off, protection on, a PTR request.
				Config: serverConfig(`  ssh_keys = ["` + sshKey + `", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAISecond second@example"]
  labels   = { role = "app", tier = "1" }
  ipv6     = false
  power_state = "stopped"
  reverse_dns = "app-1.example.com"
  rebuild_protection = true`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("faastic_server.s", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_server.s", "power_state", "stopped"),
					resource.TestCheckResourceAttr("faastic_server.s", "ssh_keys.#", "2"),
					resource.TestCheckResourceAttr("faastic_server.s", "labels.tier", "1"),
					resource.TestCheckResourceAttr("faastic_server.s", "ipv6", "false"),
					resource.TestCheckNoResourceAttr("faastic_server.s", "ipv6_address"),
					resource.TestCheckResourceAttr("faastic_server.s", "rebuild_protection", "true"),
					resource.TestCheckResourceAttr("faastic_server.s", "reverse_dns", "app-1.example.com"),
					checkCount(m, "POST services/:id/rdns", 1),
					checkCount(m, "POST orders", 1),
				),
			},
			{
				// The same plan by name instead of slug is no change.
				Config: serverConfig(`  ssh_keys = ["` + sshKey + `", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAISecond second@example"]
  labels   = { role = "app", tier = "1" }
  ipv6     = false
  power_state = "stopped"
  reverse_dns = "app-1.example.com"
  rebuild_protection = true`),
				PlanOnly: true,
			},
			{
				ResourceName: "faastic_server.s", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"accept_terms", "image", "zone", "product", "reverse_dns", "power_state"},
			},
			{
				// The server was stopped in the portal: Terraform starts it again.
				PreConfig: func() {},
				Config:    serverConfig(`  ssh_keys = ["` + sshKey + `"]`),
				Check:     resource.TestCheckResourceAttr("faastic_server.s", "power_state", "running"),
			},
		},
	})
	if n := m.Count("DELETE services/:id"); n != 1 {
		t.Fatalf("DELETE services/:id requested %d times, want 1", n)
	}
}

func TestServerPlanChecks(t *testing.T) {
	withMock(t)
	for name, tc := range map[string]struct{ config, err string }{
		"no terms": {`
resource "faastic_server" "s" {
  project_id = "` + mockapi.DefaultProjectID + `"
  name       = "x.example.com"
  product    = "vps-s2"
  zone       = "be-ghe-1"
  image      = "ubuntu-24.04"
  billing    = "credit"
}`, `Terms of Service not accepted`},
		"unknown product": {regexp.MustCompile(`"vps-s2"`).ReplaceAllString(serverConfig(``), `"vps-xxl"`), `no vps product with slug, id or name "vps-xxl"`},
	} {
		t.Run(name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testProtoV6ProviderFactories,
				Steps:                    []resource.TestStep{{Config: tc.config, ExpectError: regexp.MustCompile(tc.err)}},
			})
		})
	}
	t.Run("subscription create", func(t *testing.T) {
		resource.UnitTest(t, resource.TestCase{
			ProtoV6ProviderFactories: testProtoV6ProviderFactories,
			Steps: []resource.TestStep{{
				Config:      regexp.MustCompile(`"credit"`).ReplaceAllString(serverConfig(``), `"subscription"`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Terraform does not order subscriptions`),
			}},
		})
	})
}

func TestServerInsufficientCredit(t *testing.T) {
	m := withMock(t)
	m.SetCreditBalance(100_000) // EUR 0.10
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      serverConfig(``),
			ExpectError: regexp.MustCompile(`(?s)Insufficient credit.*Credit balance EUR 0\.10 is short by EUR 0\.39`),
		}},
	})
	if n := m.ServiceCount("vps"); n != 2 {
		t.Fatalf("a refused order left %d servers, want 2", n)
	}
}

func TestServerPostpaid(t *testing.T) {
	m := withMock(t)
	m.SetPostpaid(true, true)
	cfg := regexp.MustCompile(`"credit"`).ReplaceAllString(serverConfig(``), `"postpaid"`)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg, ExpectError: regexp.MustCompile(`Post-pay limit reached`)},
			{
				PreConfig: func() { m.SetPostpaid(true, false) },
				Config:    cfg,
				Check:     resource.TestCheckResourceAttr("faastic_server.s", "billing", "postpaid"),
			},
		},
	})
}

// A lost answer to the order is retried with the same Idempotency-Key: the
// API replays the order instead of placing a second one.
func TestServerOrderRetryIsIdempotent(t *testing.T) {
	m := withMock(t)
	m.LoseResponse["POST /v1/orgs/"+mockapi.OrgID+"/orders"] = true
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: serverConfig(``),
			Check: resource.ComposeTestCheckFunc(
				checkCount(m, "POST orders", 1),
				checkCount(m, "replayed", 1),
				func(*terraform.State) error {
					if n := m.ServiceCount("vps"); n != 3 {
						return fmt.Errorf("%d servers, want 3 (2 seeded + 1 ordered once)", n)
					}
					return nil
				},
			),
		}},
	})
}

func TestServerProvisioningFailureTaints(t *testing.T) {
	m := withMock(t)
	m.FailProvisioning()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: serverConfig(``), ExpectError: regexp.MustCompile(`provisioning failed`)},
			{
				// The failed server is in the state, tainted: the next plan replaces it, never orders twice behind it.
				Config:   serverConfig(``),
				PlanOnly: true, ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestServerSubscriptionImport(t *testing.T) {
	m := withMock(t)
	imp := `
import {
  to = faastic_server.web
  id = "` + mockapi.ServerID + `"
}
resource "faastic_server" "web" {
  project_id = "` + mockapi.DefaultProjectID + `"
  name       = "web-1.example.com"
  product    = "VPS S2"
  zone       = "be-ghe-1"
  image      = "ubuntu-24.04"
  billing    = "subscription"
  %s
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				// Imported by plan name; zone and image are only recorded.
				Config: fmt.Sprintf(imp, `labels = { role = "web", env = "prod" }`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_server.web", "billing", "subscription"),
					resource.TestCheckResourceAttr("faastic_server.web", "paid_through", "2027-01-01T00:00:00.000Z"),
					resource.TestCheckResourceAttr("faastic_server.web", "cancel_at_period_end", "false"),
					resource.TestCheckResourceAttr("faastic_server.web", "labels.env", "prod"),
					resource.TestCheckResourceAttr("faastic_server.web", "reverse_dns_current", "web-1.example.com"),
					checkCount(m, "POST orders", 0),
				),
			},
			{Config: fmt.Sprintf(imp, `labels = { role = "web", env = "prod" }`), PlanOnly: true},
			{
				Config:      regexp.MustCompile(`"subscription"`).ReplaceAllString(fmt.Sprintf(imp, ``), `"credit"`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Billing cannot be switched yet`),
			},
			{
				// A rename is an in-place update, also on a subscription (platform PR #136).
				Config:             regexp.MustCompile(`"web-1.example.com"`).ReplaceAllString(fmt.Sprintf(imp, ``), `"web-9.example.com"`),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				// The same plan by id instead of name: recorded in place, no plan change.
				Config: regexp.MustCompile(`"VPS S2"`).ReplaceAllString(fmt.Sprintf(imp, ``), `"`+mockapi.ProductID+`"`),
				Check:  resource.TestCheckResourceAttr("faastic_server.web", "product", mockapi.ProductID),
			},
			{
				Config:      fmt.Sprintf(imp, ``),
				Destroy:     true,
				ExpectError: regexp.MustCompile(`(?s)Server web-1\.example\.com is a subscription service paid until\s+2027-01-01T00:00:00\.000Z`),
			},
			{
				Config:      `# nothing`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Subscription service cannot be destroyed`),
			},
			{
				Config: `
removed {
  from = faastic_server.web
  lifecycle { destroy = false }
}`,
			},
		},
	})
	if n := m.Count("DELETE services/:id"); n != 0 {
		t.Fatalf("a subscription server got %d DELETE requests", n)
	}
	if m.ServiceCount("vps") != 2 {
		t.Fatal("the subscription server is gone")
	}
}

func TestServerCredentials(t *testing.T) {
	withMock(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `data "faastic_server_credentials" "c" { server_id = "` + mockapi.ServerID + `" }`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("data.faastic_server_credentials.c", "username", "faastic"),
				resource.TestCheckResourceAttr("data.faastic_server_credentials.c", "password", "initial-1"),
			),
		}},
	})
}

// An API without DELETE /services/{id} (before platform PR #131) must never
// let a destroy "succeed" while the server keeps running and billing.
func TestServerDestroyNeedsTerminationRoute(t *testing.T) {
	m := withMock(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: serverConfig(``)},
			{
				PreConfig:   func() { m.SetNoDeleteRoute(true) },
				Config:      serverConfig(``),
				Destroy:     true,
				ExpectError: regexp.MustCompile(`Termination not available`),
			},
			{
				// The server is still in the state; with the route back the final destroy terminates it
				// (202 terminating, then terminated on the next read).
				PreConfig: func() { m.SetNoDeleteRoute(false) },
				Config:    serverConfig(``),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if n := m.ServiceCount("vps"); n != 2 {
				return fmt.Errorf("%d servers left after destroy, want the 2 seeded ones", n)
			}
			if m.Count("DELETE services/:id") < 2 {
				return fmt.Errorf("DELETE requested %d times", m.Count("DELETE services/:id"))
			}
			return nil
		},
	})
}
