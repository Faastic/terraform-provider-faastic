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

func hostingConfig(pw, aliases, forwards, cron, reply string) string {
	return `
resource "faastic_hosting" "h" {
  project_id   = "` + mockapi.DefaultProjectID + `"
  name         = "example.com"
  product      = "web-s"
  billing      = "credit"
  accept_terms = true
  domain       = "example.com"
}
resource "faastic_hosting_website" "shop" {
  hosting_id   = faastic_hosting.h.id
  domain       = "shop.example.com"
  aliases      = ` + aliases + `
  php_version  = "8.2"
  lets_encrypt = true
  force_ssl    = true
}
resource "faastic_hosting_mail_domain" "org" {
  hosting_id = faastic_hosting.h.id
  domain     = "example.org"
  antivirus  = false
  catchall   = "info@example.org"
}
resource "faastic_hosting_mailbox" "info" {
  hosting_id = faastic_hosting.h.id
  domain     = faastic_hosting_mail_domain.org.domain
  account    = "info"
  password   = "` + pw + `"
  quota_mb   = 1024
  forwards   = ` + forwards + `
  ` + reply + `
}
resource "faastic_hosting_database" "shop" {
  hosting_id = faastic_hosting.h.id
  name       = "shop"
  password   = "` + pw + `"
}
resource "faastic_hosting_cron_job" "c" {
  hosting_id = faastic_hosting.h.id
  minute     = "` + cron + `"
  command    = "php cron.php"
}
`
}

func TestHostingOnCredit(t *testing.T) {
	m := withMock(t)
	var hid string
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if n := m.ServiceCount("shared_hosting"); n != 0 {
				return fmt.Errorf("%d hosting accounts left after destroy", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: hostingConfig("first-Pa55word", `["store.example.com"]`, `["a@example.net"]`, "15", ``),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_hosting.h", "billing", "credit"),
					resource.TestCheckResourceAttr("faastic_hosting.h", "status", "active"),
					resource.TestMatchResourceAttr("faastic_hosting.h", "username", regexp.MustCompile(`^u[0-9a-f]{6}$`)),
					resource.TestCheckNoResourceAttr("faastic_hosting.h", "zone"),
					resource.TestCheckResourceAttr("faastic_hosting_website.shop", "aliases.#", "1"),
					resource.TestCheckResourceAttr("faastic_hosting_website.shop", "php_version", "8.2"),
					resource.TestCheckResourceAttr("faastic_hosting_website.shop", "lets_encrypt", "true"),
					resource.TestCheckResourceAttr("faastic_hosting_website.shop", "force_ssl", "true"),
					resource.TestCheckResourceAttr("faastic_hosting_website.shop", "ip_address", "192.0.2.80"),
					resource.TestCheckResourceAttr("faastic_hosting_mail_domain.org", "antivirus", "false"),
					resource.TestCheckResourceAttr("faastic_hosting_mail_domain.org", "dkim", "true"),
					resource.TestCheckResourceAttr("faastic_hosting_mail_domain.org", "dns_records.#", "4"),
					resource.TestCheckResourceAttr("faastic_hosting_mailbox.info", "address", "info@example.org"),
					resource.TestCheckResourceAttr("faastic_hosting_mailbox.info", "quota_mb", "1024"),
					resource.TestCheckResourceAttr("faastic_hosting_database.shop", "type", "mysql"),
					resource.TestMatchResourceAttr("faastic_hosting_database.shop", "full_name", regexp.MustCompile(`^u[0-9a-f]{6}_shop$`)),
					resource.TestCheckResourceAttr("faastic_hosting_database.shop", "user", "shop"),
					resource.TestCheckResourceAttr("faastic_hosting_cron_job.c", "id", "1"),
					resource.TestCheckResourceAttr("faastic_hosting_cron_job.c", "hour", "*"),
					func(s *terraform.State) error {
						hid = s.RootModule().Resources["faastic_hosting.h"].Primary.ID
						// The order made the main domain's website and mail domain; plus ours.
						if web, mail, dbs, cron := m.HostingCount(hid); web != 2 || mail != 2 || dbs != 1 || cron != 1 {
							return fmt.Errorf("hosting holds web=%d mail=%d dbs=%d cron=%d", web, mail, dbs, cron)
						}
						return nil
					},
				),
			},
			// Passwords, aliases, forwards, autoreply and the schedule change in place.
			{
				Config: hostingConfig("second-Pa55word", `["store.example.com", "boutique.example.com"]`, `[]`, "*/10", `autoreply = "Away"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("faastic_hosting.h", plancheck.ResourceActionNoop),
					plancheck.ExpectResourceAction("faastic_hosting_mailbox.info", plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction("faastic_hosting_database.shop", plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction("faastic_hosting_cron_job.c", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_hosting_website.shop", "aliases.#", "2"),
					resource.TestCheckResourceAttr("faastic_hosting_mailbox.info", "forwards.#", "0"),
					resource.TestCheckResourceAttr("faastic_hosting_mailbox.info", "autoreply", "Away"),
					resource.TestCheckResourceAttr("faastic_hosting_cron_job.c", "minute", "*/10"),
					func(*terraform.State) error {
						if pw := m.MailboxPassword(hid, "example.org", "info"); pw != "second-Pa55word" {
							return fmt.Errorf("mailbox password %q", pw)
						}
						return nil
					},
				),
			},
			{ResourceName: "faastic_hosting.h", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"accept_terms", "product"}},
			{ResourceName: "faastic_hosting_website.shop", ImportState: true, ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "domain",
				ImportStateIdFunc: func(*terraform.State) (string, error) { return hid + "/shop.example.com", nil }},
			{ResourceName: "faastic_hosting_mail_domain.org", ImportState: true, ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "domain",
				ImportStateIdFunc: func(*terraform.State) (string, error) { return hid + "/example.org", nil }},
			{ResourceName: "faastic_hosting_mailbox.info", ImportState: true, ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "account",
				ImportStateVerifyIgnore: []string{"password"},
				ImportStateIdFunc:       func(*terraform.State) (string, error) { return hid + "/example.org/info", nil }},
			{ResourceName: "faastic_hosting_database.shop", ImportState: true, ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "full_name",
				ImportStateVerifyIgnore: []string{"password"},
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return hid + "/" + s.RootModule().Resources["faastic_hosting_database.shop"].Primary.Attributes["full_name"], nil
				}},
			{ResourceName: "faastic_hosting_cron_job.c", ImportState: true, ImportStateVerify: true,
				ImportStateIdFunc: func(*terraform.State) (string, error) { return hid + "/1", nil }},
		},
	})
}

// The main domain's website exists after the order: creating it again is
// refused with the API's conflict, so it is imported instead.
func TestHostingMainWebsiteIsImported(t *testing.T) {
	withMock(t)
	cfg := `
resource "faastic_hosting" "h" {
  project_id   = "` + mockapi.DefaultProjectID + `"
  name         = "example.com"
  product      = "web-s"
  billing      = "credit"
  accept_terms = true
  domain       = "example.com"
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{Config: cfg + `
resource "faastic_hosting_website" "main" {
  hosting_id = faastic_hosting.h.id
  domain     = "example.com"
}`, ExpectError: regexp.MustCompile(`already exists`)},
			{Config: cfg + `
import {
  to = faastic_hosting_website.main
  id = "${faastic_hosting.h.id}/example.com"
}
resource "faastic_hosting_website" "main" {
  hosting_id = faastic_hosting.h.id
  domain     = "example.com"
}`, Check: resource.TestCheckResourceAttr("faastic_hosting_website.main", "aliases.#", "0")},
		},
	})
}
