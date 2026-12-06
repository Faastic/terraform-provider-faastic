// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/Faastic/terraform-provider-faastic/internal/mockapi"
)

const domainContacts = `
resource "faastic_domain_contact" "owner" {
  first_name = "Ada"
  last_name  = "Lovelace"
  email      = "ada@example.com"
  phone      = "+32.92345678"
  street     = "Main Street"
  zipcode    = "9000"
  city       = "Ghent"
  country    = "BE"
}
resource "faastic_domain_contact" "tech" {
  first_name = "Tech"
  last_name  = "Person"
  email      = "tech@example.com"
  phone      = "+32.92345679"
  street     = "Main Street"
  zipcode    = "9000"
  city       = "Ghent"
  country    = "BE"
}
`

func TestDomainOnCredit(t *testing.T) {
	m := withMock(t)
	cfg := func(extra string) string {
		return domainContacts + `
resource "faastic_domain" "d" {
  name                  = "shop-example.be"
  billing               = "credit"
  accept_terms          = true
  years                 = 2
  registrant_contact_id = faastic_domain_contact.owner.id
` + extra + `
}`
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg(`  transfer_lock = false`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_domain.d", "billing", "credit"),
					resource.TestCheckResourceAttr("faastic_domain.d", "status", "active"),
					resource.TestCheckResourceAttr("faastic_domain.d", "expires_at", "2028-12-05T00:00:00.000Z"),
					resource.TestCheckResourceAttr("faastic_domain.d", "transfer_lock", "false"),
					resource.TestCheckResourceAttr("faastic_domain.d", "nameservers.#", "2"),
					resource.TestCheckResourceAttr("faastic_domain.d", "project_id", mockapi.DefaultProjectID),
				),
			},
			{
				Config: cfg(`  nameservers = ["ns1.example.net", "ns2.example.net"]
  tech_contact_id = faastic_domain_contact.tech.id`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_domain.d", "nameservers.0", "ns1.example.net"),
					resource.TestCheckResourceAttr("faastic_domain.d", "transfer_lock", "false"),
					checkCount(m, "PUT domains/:id/contacts", 1),
				),
			},
			{
				Config:      cfg(`  auto_renew = false`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`auto_renew is for subscription domains`),
			},
			{
				ResourceName: "faastic_domain.d", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"accept_terms", "years", "registrant_contact_id", "tech_contact_id"},
			},
			{
				// Destroy keeps the domain and does not touch a credit domain's renewal.
				Config: domainContacts,
				Check:  checkCount(m, "PUT domains/:id/autorenew", 0),
			},
		},
	})
	if n := m.ServiceCount("domain"); n != 2 {
		t.Fatalf("%d domains after destroy, want 2 (the seeded one and the kept one)", n)
	}
}

func TestDomainSubscriptionImportAndForget(t *testing.T) {
	m := withMock(t)
	cfg := `
import {
  to = faastic_domain.d
  id = "` + mockapi.DomainServiceID + `"
}
resource "faastic_domain" "d" {
  name    = "` + mockapi.DomainName + `"
  billing = "subscription"
  %s
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(cfg, `transfer_lock = false`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_domain.d", "billing", "subscription"),
					resource.TestCheckResourceAttr("faastic_domain.d", "auto_renew", "true"),
					resource.TestCheckResourceAttr("faastic_domain.d", "transfer_lock", "false"),
					resource.TestCheckResourceAttr("faastic_domain.d", "paid_through", "2027-01-01T00:00:00.000Z"),
					checkCount(m, "POST domains/order", 0),
				),
			},
			{
				Config: fmt.Sprintf(cfg, `registrant_contact_id = "0b6c1a2e-0000-4000-8000-000000000999"`),
				Check:  resource.TestCheckResourceAttr("faastic_domain.d", "registrant_contact_id", "0b6c1a2e-0000-4000-8000-000000000999"),
			},
			{
				Config:      fmt.Sprintf(cfg, `registrant_contact_id = "0b6c1a2e-0000-4000-8000-000000000998"`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Owner changes need the portal`),
			},
			{
				// Destroy of a subscription domain is refused (it would cancel it) ...
				Config:      fmt.Sprintf(cfg, `registrant_contact_id = "0b6c1a2e-0000-4000-8000-000000000999"`),
				Destroy:     true,
				ExpectError: regexp.MustCompile(`Subscription service cannot be destroyed`),
			},
			{
				// ... a removed block stops managing it without touching it.
				Config: `
removed {
  from = faastic_domain.d
  lifecycle { destroy = false }
}`,
				Check: checkCount(m, "PUT domains/:id/autorenew", 0),
			},
		},
	})
	if n := m.ServiceCount("domain"); n != 1 {
		t.Fatalf("%d domains, want the seeded one kept", n)
	}
}

func TestDomainInsufficientCredit(t *testing.T) {
	m := withMock(t)
	m.SetCreditBalance(5_000_000)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `
resource "faastic_domain" "d" {
  name         = "shop-example.be"
  billing      = "credit"
  accept_terms = true
}`,
			ExpectError: regexp.MustCompile(`(?s)Credit balance EUR 5\.00 is short by EUR 4\.00`),
		}},
	})
}
