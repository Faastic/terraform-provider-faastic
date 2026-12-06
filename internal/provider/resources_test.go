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

func TestProjectResource(t *testing.T) {
	withMock(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `resource "faastic_project" "p" { name = "Shop" }`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_project.p", "slug", "shop"),
					resource.TestCheckResourceAttr("faastic_project.p", "is_default", "false"),
					resource.TestCheckResourceAttrSet("faastic_project.p", "id"),
				),
			},
			{
				Config: `resource "faastic_project" "p" { name = "Shop EU" }`,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("faastic_project.p", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_project.p", "name", "Shop EU"),
					resource.TestCheckResourceAttr("faastic_project.p", "slug", "shop"),
				),
			},
			{ResourceName: "faastic_project.p", ImportState: true, ImportStateVerify: true},
			{
				ResourceName: "faastic_project.p", ImportState: true, ImportStateId: "not-a-uuid",
				ExpectError: regexp.MustCompile(`Invalid import ID`),
			},
		},
	})
}

func TestDefaultProjectCannotBeDeleted(t *testing.T) {
	withMock(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
import {
  to = faastic_project.d
  id = "` + mockapi.DefaultProjectID + `"
}
resource "faastic_project" "d" { name = "Default" }`,
				Check: resource.TestCheckResourceAttr("faastic_project.d", "is_default", "true"),
			},
			{
				Config:      `resource "faastic_project" "d" { name = "Default" }`,
				Destroy:     true,
				ExpectError: regexp.MustCompile(`The Default project cannot be deleted`),
			},
			{
				// Let the test framework's own destroy succeed.
				Config: `
removed {
  from = faastic_project.d
  lifecycle { destroy = false }
}`,
			},
		},
	})
}

const zoneConfig = `
resource "faastic_dns_zone" "z" {
  name   = "example.com"
  dnssec = %t
}
`

func TestDNSZoneAndRecords(t *testing.T) {
	withMock(t)
	records := `
resource "faastic_dns_record" "www" {
  zone_id = faastic_dns_zone.z.id
  name    = "www"
  type    = "A"
  content = "203.0.113.10"
}
resource "faastic_dns_record" "mx" {
  zone_id  = faastic_dns_zone.z.id
  name     = "@"
  type     = "MX"
  content  = "mail.example.com"
  priority = 10
  ttl      = 300
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(zoneConfig, false) + records,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_dns_zone.z", "project_id", mockapi.DefaultProjectID),
					resource.TestCheckResourceAttr("faastic_dns_zone.z", "domain_service_id", mockapi.DomainServiceID),
					resource.TestCheckResourceAttr("faastic_dns_zone.z", "dnssec", "false"),
					resource.TestCheckResourceAttr("faastic_dns_record.www", "fqdn", "www.example.com"),
					resource.TestCheckResourceAttr("faastic_dns_record.www", "ttl", "3600"),
					resource.TestCheckNoResourceAttr("faastic_dns_record.www", "priority"),
					resource.TestCheckResourceAttr("faastic_dns_record.mx", "fqdn", "example.com"),
					resource.TestCheckResourceAttr("faastic_dns_record.mx", "priority", "10"),
				),
			},
			{
				// DNSSEC on, a content change in place, and a spelling of the same name that is no replacement.
				Config: fmt.Sprintf(zoneConfig, true) + `
resource "faastic_dns_record" "www" {
  zone_id = faastic_dns_zone.z.id
  name    = "www.example.com"
  type    = "A"
  content = "203.0.113.11"
}
resource "faastic_dns_record" "mx" {
  zone_id  = faastic_dns_zone.z.id
  name     = "@"
  type     = "MX"
  content  = "mail.example.com"
  priority = 10
  ttl      = 300
}`,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("faastic_dns_zone.z", plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction("faastic_dns_record.www", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_dns_zone.z", "dnssec", "true"),
					resource.TestCheckResourceAttr("faastic_dns_record.www", "content", "203.0.113.11"),
					resource.TestCheckResourceAttr("faastic_dns_record.www", "name", "www.example.com"),
				),
			},
			{
				// Removing the priority replaces the record: the API cannot clear one.
				Config: fmt.Sprintf(zoneConfig, true) + `
resource "faastic_dns_record" "www" {
  zone_id = faastic_dns_zone.z.id
  name    = "www.example.com"
  type    = "A"
  content = "203.0.113.11"
}
resource "faastic_dns_record" "mx" {
  zone_id  = faastic_dns_zone.z.id
  name     = "@"
  type     = "MX"
  content  = "10 mail.example.com"
  ttl      = 300
}`,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("faastic_dns_record.mx", plancheck.ResourceActionDestroyBeforeCreate),
				}},
			},
			{
				// An import writes the name relative to the zone ("www"); the configuration spells it in full.
				ResourceName: "faastic_dns_record.www", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"name"},
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs := s.RootModule().Resources["faastic_dns_record.www"]
					return rs.Primary.Attributes["zone_id"] + "/" + rs.Primary.ID, nil
				},
			},
			{ResourceName: "faastic_dns_zone.z", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"point_nameservers"}},
		},
	})
}

func TestDNSRecordDuplicateIsRefused(t *testing.T) {
	withMock(t)
	rec := func(label string) string {
		return fmt.Sprintf(`
resource "faastic_dns_record" "%s" {
  zone_id = faastic_dns_zone.z.id
  name    = "www"
  type    = "A"
  content = "203.0.113.10"
}`, label)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: fmt.Sprintf(zoneConfig, false) + rec("a")},
			{
				Config:      fmt.Sprintf(zoneConfig, false) + rec("a") + rec("b"),
				ExpectError: regexp.MustCompile(`(?s)Resource already exists.*terraform import faastic_dns_record`),
			},
		},
	})
}

func TestDNSZoneForeignDomainIsRefused(t *testing.T) {
	withMock(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      `resource "faastic_dns_zone" "z" { name = "not-ours.example" }`,
				ExpectError: regexp.MustCompile(`registered with us`),
			},
			{
				Config:      `resource "faastic_dns_zone" "z" { name = "Example.com." }`,
				ExpectError: regexp.MustCompile(`lower-case domain name`),
			},
		},
	})
}

func TestNetworkAndAttachment(t *testing.T) {
	withMock(t)
	cfg := `
resource "faastic_private_network" "n" {
  name = "backend"
  cidr = "10.20.0.0/24"
}
resource "faastic_private_network_attachment" "web" {
  network_id = faastic_private_network.n.id
  service_id = "` + mockapi.ServerID + `"
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet("faastic_private_network.n", "vlan_tag"),
					resource.TestCheckResourceAttr("faastic_private_network_attachment.web", "address", "10.20.0.10"),
					resource.TestCheckResourceAttr("faastic_private_network_attachment.web", "nic", "net1"),
				),
			},
			{Config: cfg + `data "faastic_private_network" "byname" { name = "backend" }`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("data.faastic_private_network.byname", "members.#", "1"),
					resource.TestCheckResourceAttr("data.faastic_private_network.byname", "members.0.service_id", mockapi.ServerID),
				)},
			{ResourceName: "faastic_private_network.n", ImportState: true, ImportStateVerify: true},
			{
				ResourceName: "faastic_private_network_attachment.web", ImportState: true, ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return s.RootModule().Resources["faastic_private_network.n"].Primary.ID + "/" + mockapi.ServerID, nil
				},
			},
			{
				// A rename is in place (PATCH /networks/{id}, platform PR #131).
				Config: `
resource "faastic_private_network" "n" {
  name = "backend-2"
  cidr = "10.20.0.0/24"
}`,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("faastic_private_network.n", plancheck.ResourceActionUpdate),
				}},
				Check: resource.TestCheckResourceAttr("faastic_private_network.n", "name", "backend-2"),
			},
			{
				// A new range replaces it.
				Config: `
resource "faastic_private_network" "n" {
  name = "backend-2"
  cidr = "10.30.0.0/24"
}`,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("faastic_private_network.n", plancheck.ResourceActionDestroyBeforeCreate),
				}},
			},
		},
	})
}

func TestFirewallAndAttachment(t *testing.T) {
	withMock(t)
	fw := func(rules string) string {
		return `
resource "faastic_firewall" "web" {
  name  = "web"
` + rules + `
}
resource "faastic_firewall_attachment" "web1" {
  firewall_id = faastic_firewall.web.id
  service_id  = "` + mockapi.ServerID + `"
}
`
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fw(`
  rules = [
    { action = "ACCEPT", protocol = "tcp", port = "443", comment = "https" },
    { action = "ACCEPT", protocol = "tcp", port = "22", source = "198.51.100.0/24" },
    { action = "DROP" },
  ]`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_firewall.web", "rules.#", "3"),
					resource.TestCheckResourceAttr("faastic_firewall.web", "rules.1.source", "198.51.100.0/24"),
					resource.TestCheckNoResourceAttr("faastic_firewall.web", "rules.2.protocol"),
					resource.TestCheckResourceAttr("faastic_firewall_attachment.web1", "last_synced_at", "2026-12-05T10:00:00.000Z"),
					resource.TestCheckNoResourceAttr("faastic_firewall_attachment.web1", "last_error"),
				),
			},
			{
				// The attachment shows up in service_ids after a refresh.
				Config: fw(`
  rules = [
    { action = "ACCEPT", protocol = "tcp", port = "443", comment = "https" },
  ]`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_firewall.web", "rules.#", "1"),
					resource.TestCheckResourceAttr("faastic_firewall.web", "service_ids.#", "1"),
				),
			},
			{
				Config: fw(""),
				Check:  resource.TestCheckNoResourceAttr("faastic_firewall.web", "rules"),
			},
			{ResourceName: "faastic_firewall.web", ImportState: true, ImportStateVerify: true},
			{
				ResourceName: "faastic_firewall_attachment.web1", ImportState: true, ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return s.RootModule().Resources["faastic_firewall.web"].Primary.ID + "/" + mockapi.ServerID, nil
				},
			},
		},
	})
}

func TestFirewallRuleValidation(t *testing.T) {
	withMock(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `resource "faastic_firewall" "f" {
  name  = "f"
  rules = [{ action = "allow" }]
}`,
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`value must be one of`),
		}},
	})
}

func TestFirewallAttachmentToNonServerFails(t *testing.T) {
	withMock(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `
resource "faastic_firewall" "f" { name = "f" }
resource "faastic_firewall_attachment" "a" {
  firewall_id = faastic_firewall.f.id
  service_id  = "` + mockapi.DomainServiceID + `"
}`,
			ExpectError: regexp.MustCompile(`weren't found in this organization`),
		}},
	})
}

func TestDomainContact(t *testing.T) {
	withMock(t)
	cfg := func(city string) string {
		return `
resource "faastic_domain_contact" "owner" {
  label      = "Company owner"
  first_name = "Ada"
  last_name  = "Peeters"
  email      = "ada@example.com"
  phone      = "+32.471234567"
  street     = "Korenmarkt"
  number     = "1"
  zipcode    = "9000"
  city       = "` + city + `"
  country    = "BE"
}`
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg("Gent"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet("faastic_domain_contact.owner", "id"),
					resource.TestCheckNoResourceAttr("faastic_domain_contact.owner", "company_name"),
				),
			},
			{
				Config: cfg("Ghent"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("faastic_domain_contact.owner", plancheck.ResourceActionDestroyBeforeCreate),
				}},
			},
			{ResourceName: "faastic_domain_contact.owner", ImportState: true, ImportStateVerify: true},
		},
	})
}

func TestDataSources(t *testing.T) {
	withMock(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `
resource "faastic_dns_zone" "z" { name = "example.com" }
resource "faastic_firewall" "f" {
  name  = "ssh"
  rules = [{ action = "ACCEPT", protocol = "tcp", port = "22" }]
}
data "faastic_project" "default" { default = true }
data "faastic_project" "byname" { name = "Default" }
data "faastic_projects" "all" {}
data "faastic_services" "web" {
  type   = "vps"
  labels = { role = "web" }
}
data "faastic_services" "domains" { type = "domain" }
data "faastic_service" "one" { id = "` + mockapi.ServerID + `" }
data "faastic_zones" "all" {}
data "faastic_zone" "ghent" { slug = "be-ghe-1" }
data "faastic_images" "ghent" { zone = "be-ghe-1" }
data "faastic_image" "ubuntu" {
  slug = "ubuntu-24.04"
  zone = data.faastic_zone.ghent.id
}
data "faastic_products" "vps" { type = "vps" }
data "faastic_product" "s2" {
  name = "VPS S2"
  type = "vps"
}
data "faastic_dns_zone" "z" {
  name       = "example.com"
  depends_on = [faastic_dns_zone.z]
}
data "faastic_firewall" "f" {
  name       = "ssh"
  depends_on = [faastic_firewall.f]
}
`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("data.faastic_project.default", "id", mockapi.DefaultProjectID),
				resource.TestCheckResourceAttr("data.faastic_project.byname", "is_default", "true"),
				resource.TestCheckResourceAttr("data.faastic_projects.all", "projects.#", "1"),
				resource.TestCheckResourceAttr("data.faastic_services.web", "services.#", "2"),
				resource.TestCheckResourceAttr("data.faastic_services.domains", "services.#", "1"),
				resource.TestCheckResourceAttr("data.faastic_service.one", "label", "VPS S2 · web-1.example.com"),
				resource.TestCheckResourceAttr("data.faastic_service.one", "name", "web-1.example.com"),
				resource.TestCheckResourceAttr("data.faastic_service.one", "labels.role", "web"),
				resource.TestCheckResourceAttr("data.faastic_zones.all", "zones.0.slug", "be-ghe-1"),
				resource.TestCheckResourceAttr("data.faastic_zone.ghent", "id", mockapi.ZoneID),
				resource.TestCheckResourceAttr("data.faastic_images.ghent", "images.#", "1"),
				resource.TestCheckResourceAttr("data.faastic_image.ubuntu", "id", mockapi.ImageID),
				resource.TestCheckResourceAttr("data.faastic_products.vps", "products.#", "2"),
				resource.TestCheckResourceAttr("data.faastic_product.s2", "prices.0.amount_cents", "1500"),
				resource.TestCheckResourceAttrPair("data.faastic_dns_zone.z", "id", "faastic_dns_zone.z", "id"),
				resource.TestCheckResourceAttr("data.faastic_firewall.f", "rules.0.port", "22"),
			),
		}},
	})
}

func TestDataSourceLookupErrors(t *testing.T) {
	withMock(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `data "faastic_zone" "x" { slug = "nl-ams-9" }`, ExpectError: regexp.MustCompile(`No zone found`)},
			{Config: `data "faastic_project" "x" {}`, ExpectError: regexp.MustCompile(`(?i)exactly one of`)},
			{Config: `data "faastic_image" "x" {
  slug = "ubuntu-24.04"
  zone = "nl-ams-9"
}`, ExpectError: regexp.MustCompile(`No image found`)},
		},
	})
}

func TestDNSRecordRenameReplaces(t *testing.T) {
	withMock(t)
	rec := func(name string) string {
		return fmt.Sprintf(zoneConfig, false) + `
resource "faastic_dns_record" "r" {
  zone_id = faastic_dns_zone.z.id
  name    = "` + name + `"
  type    = "CNAME"
  content = "lb.example.net"
}`
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: rec("app")},
			{
				Config: rec("api"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("faastic_dns_record.r", plancheck.ResourceActionDestroyBeforeCreate),
				}},
				Check: resource.TestCheckResourceAttr("faastic_dns_record.r", "fqdn", "api.example.com"),
			},
		},
	})
}

// A record deleted outside Terraform is dropped from the state and planned again.
func TestDNSRecordDriftRecreates(t *testing.T) {
	m := withMock(t)
	cfg := fmt.Sprintf(zoneConfig, false) + `
resource "faastic_dns_record" "r" {
  zone_id = faastic_dns_zone.z.id
  name    = "www"
  type    = "A"
  content = "203.0.113.10"
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{
				PreConfig: func() { m.DropAllRecords() },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("faastic_dns_record.r", plancheck.ResourceActionCreate),
				}},
			},
		},
	})
}
