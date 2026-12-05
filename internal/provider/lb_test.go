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

func lbImportID(name string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		r := s.RootModule().Resources[name]
		if r == nil {
			return "", fmt.Errorf("%s not in state", name)
		}
		return r.Primary.Attributes["load_balancer_id"] + "/" + r.Primary.ID, nil
	}
}

func TestLoadBalancerConfiguration(t *testing.T) {
	m := withMock(t)
	cfg := func(https, target string) string {
		return `
resource "faastic_load_balancer_certificate" "www" {
  name    = "www"
  type    = "managed"
  domains = ["www.example.com", "example.com"]
}
resource "faastic_load_balancer_service" "https" {
  load_balancer_id = "` + mockapi.LoadBalancerID + `"
  protocol         = "https"
  certificate_ids  = [faastic_load_balancer_certificate.www.id]
` + https + `
}
resource "faastic_load_balancer_service" "tcp" {
  load_balancer_id = "` + mockapi.LoadBalancerID + `"
  protocol         = "tcp"
  listen_port      = 25
}
resource "faastic_load_balancer_target" "web1" {
  load_balancer_id = "` + mockapi.LoadBalancerID + `"
  server_id        = "` + mockapi.ServerID + `"
` + target + `
}
resource "faastic_load_balancer_target" "ext" {
  load_balancer_id = "` + mockapi.LoadBalancerID + `"
  ip               = "2001:DB8::7"
}
data "faastic_load_balancer" "lb" {
  name       = "lb-1"
  depends_on = [faastic_load_balancer_service.https, faastic_load_balancer_service.tcp, faastic_load_balancer_target.web1, faastic_load_balancer_target.ext]
}
`
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg(`  listen_port = 443
  destination_port = 8080
  http_redirect = true
  health_check = { path = "/healthz", expect_status = "2XX" }`, ""),
				ExpectError: regexp.MustCompile(`must be a code like 200`),
			},
			{
				Config: cfg(`  listen_port = 443
  destination_port = 8080
  http_redirect = true
  health_check = { path = "/healthz", expect_status = "2xx" }`, ""),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_load_balancer_service.https", "health_check.protocol", "http"),
					resource.TestCheckResourceAttr("faastic_load_balancer_service.https", "health_check.interval", "10"),
					resource.TestCheckResourceAttr("faastic_load_balancer_service.https", "certificate_ids.#", "1"),
					resource.TestCheckResourceAttr("faastic_load_balancer_service.tcp", "destination_port", "25"),
					resource.TestCheckResourceAttr("faastic_load_balancer_service.tcp", "health_check.protocol", "tcp"),
					resource.TestCheckNoResourceAttr("faastic_load_balancer_service.tcp", "health_check.path"),
					resource.TestCheckResourceAttr("faastic_load_balancer_service.tcp", "certificate_ids.#", "0"),
					resource.TestCheckResourceAttr("faastic_load_balancer_target.web1", "weight", "1"),
					resource.TestCheckResourceAttr("faastic_load_balancer_target.web1", "enabled", "true"),
					resource.TestCheckResourceAttr("faastic_load_balancer_target.web1", "address", "198.51.100.20"),
					// The configured spelling of an IPv6 address is kept.
					resource.TestCheckResourceAttr("faastic_load_balancer_target.ext", "ip", "2001:DB8::7"),
					resource.TestCheckResourceAttr("faastic_load_balancer_certificate.www", "status", "pending"),
					resource.TestCheckResourceAttr("data.faastic_load_balancer.lb", "listeners.#", "2"),
					resource.TestCheckResourceAttr("data.faastic_load_balancer.lb", "targets.#", "2"),
					resource.TestCheckResourceAttr("data.faastic_load_balancer.lb", "in_sync", "true"),
					resource.TestCheckResourceAttr("data.faastic_load_balancer.lb", "ipv4_address", "203.0.113.10"),
					resource.TestCheckResourceAttr("data.faastic_load_balancer.lb", "limits.max_listeners", "5"),
				),
			},
			{
				// In place: port, health check, weight, enabled. No explicit apply call.
				PreConfig: m.IssueCertificates,
				Config: cfg(`  listen_port = 8443
  destination_port = 8080
  health_check = { path = "/up", interval = 5 }`, `  weight = 3
  enabled = false`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("faastic_load_balancer_service.https", plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction("faastic_load_balancer_target.web1", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_load_balancer_service.https", "listen_port", "8443"),
					resource.TestCheckResourceAttr("faastic_load_balancer_service.https", "http_redirect", "false"),
					resource.TestCheckResourceAttr("faastic_load_balancer_service.https", "health_check.interval", "5"),
					resource.TestCheckResourceAttr("faastic_load_balancer_target.web1", "weight", "3"),
					resource.TestCheckResourceAttr("faastic_load_balancer_target.web1", "enabled", "false"),
					resource.TestCheckResourceAttr("faastic_load_balancer_certificate.www", "status", "issued"),
					func(*terraform.State) error {
						if n := m.Count("POST services/:id/lb/apply"); n != 0 {
							return fmt.Errorf("the provider called lb/apply %d times; it must never", n)
						}
						return nil
					},
				),
			},
			{ResourceName: "faastic_load_balancer_service.https", ImportState: true, ImportStateVerify: true, ImportStateIdFunc: lbImportID("faastic_load_balancer_service.https")},
			{ResourceName: "faastic_load_balancer_target.web1", ImportState: true, ImportStateVerify: true, ImportStateIdFunc: lbImportID("faastic_load_balancer_target.web1")},
			{ResourceName: "faastic_load_balancer_target.ext", ImportState: true, ImportStateVerify: true, ImportStateIdFunc: lbImportID("faastic_load_balancer_target.ext")},
			{ResourceName: "faastic_load_balancer_certificate.www", ImportState: true, ImportStateVerify: true},
			{
				// Renaming a certificate is in place; new domains replace it.
				Config: `
resource "faastic_load_balancer_certificate" "www" {
  name    = "www-renamed"
  type    = "managed"
  domains = ["www.example.com", "example.com"]
}`,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("faastic_load_balancer_certificate.www", plancheck.ResourceActionUpdate),
				}},
				Check: resource.TestCheckResourceAttr("faastic_load_balancer_certificate.www", "name", "www-renamed"),
			},
			{
				Config: `
resource "faastic_load_balancer_certificate" "www" {
  name    = "www-renamed"
  type    = "managed"
  domains = ["www.example.com"]
}`,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("faastic_load_balancer_certificate.www", plancheck.ResourceActionDestroyBeforeCreate),
				}},
			},
		},
	})
}

func TestLoadBalancerUploadedCertificate(t *testing.T) {
	withMock(t)
	cfg := func(name string) string {
		return `
resource "faastic_load_balancer_certificate" "own" {
  name        = "` + name + `"
  type        = "uploaded"
  certificate = "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"
  private_key = "-----BEGIN PRIVATE KEY-----\nMIIE\n-----END PRIVATE KEY-----\n"
}`
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg("own"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_load_balancer_certificate.own", "status", "issued"),
					resource.TestCheckResourceAttr("faastic_load_balancer_certificate.own", "domains.#", "1"),
					resource.TestCheckResourceAttr("faastic_load_balancer_certificate.own", "not_after", "2027-03-01T00:00:00.000Z"),
				),
			},
			{
				Config: `
resource "faastic_load_balancer_certificate" "own" {
  name = "own"
  type = "uploaded"
}`,
				ExpectError: regexp.MustCompile(`certificate and private_key required`),
			},
			{Config: cfg("own"), PlanOnly: true},
			{
				// The key is never returned: after an import the configuration supplies it, in place.
				ResourceName: "faastic_load_balancer_certificate.own", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"certificate", "private_key"},
			},
		},
	})
}

func TestLoadBalancerManagedListenerIsNeverImported(t *testing.T) {
	m := withMock(t)
	id := m.AddManagedListener(443)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				// Shown by the data source, marked.
				Config: `data "faastic_load_balancer" "lb" { id = "` + mockapi.LoadBalancerID + `" }`,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("data.faastic_load_balancer.lb", "listeners.#", "1"),
					resource.TestCheckResourceAttr("data.faastic_load_balancer.lb", "listeners.0.managed_by", "k8s:default/web/443"),
				),
			},
			{
				Config: `
import {
  to = faastic_load_balancer_service.k8s
  id = "` + mockapi.LoadBalancerID + `/` + id + `"
}
resource "faastic_load_balancer_service" "k8s" {
  load_balancer_id = "` + mockapi.LoadBalancerID + `"
  protocol         = "tcp"
  listen_port      = 443
}`,
				ExpectError: regexp.MustCompile(`Listener managed by Kubernetes`),
			},
		},
	})
	if n := m.Count("PATCH services/:id/lb/services/:id") + m.Count("DELETE services/:id/lb/services/:id"); n != 0 {
		t.Fatalf("the provider changed a Kubernetes listener %d times", n)
	}
}

func TestLoadBalancerServiceValidation(t *testing.T) {
	withMock(t)
	for name, tc := range map[string]struct{ body, err string }{
		"https without certificate": {`protocol = "https"
  listen_port = 443`, `certificate_ids required`},
		"redirect on http": {`protocol = "http"
  listen_port = 80
  http_redirect = true`, `http_redirect needs https`},
		"acme port": {`protocol = "tcp"
  listen_port = 8402`, `8402`},
		"path on tcp check": {`protocol = "tcp"
  listen_port = 5432
  health_check = { path = "/x" }`, `path and expect_status need an HTTP check`},
		"duplicate port": {`protocol = "tcp"
  listen_port = 25
}
resource "faastic_load_balancer_service" "dup" {
  load_balancer_id = "` + mockapi.LoadBalancerID + `"
  protocol = "tcp"
  listen_port = 25`, `already used`},
	} {
		t.Run(name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testProtoV6ProviderFactories,
				Steps: []resource.TestStep{{
					Config: `
resource "faastic_load_balancer_service" "s" {
  load_balancer_id = "` + mockapi.LoadBalancerID + `"
  ` + tc.body + `
}`,
					ExpectError: regexp.MustCompile(tc.err),
				}},
			})
		})
	}
}

func TestLoadBalancerTargetValidation(t *testing.T) {
	withMock(t)
	for name, tc := range map[string]struct{ body, err string }{
		"neither":       {``, `Missing Attribute Configuration`},
		"both":          {`server_id = "` + mockapi.ServerID + `"` + "\n" + `ip = "198.51.100.7"`, `(?s)Invalid Attribute Combination`},
		"bad ip":        {`ip = "198.51.100.0/24"`, `Invalid IP address`},
		"not a server":  {`server_id = "` + mockapi.DomainServiceID + `"`, `Server not found`},
		"weight bounds": {`ip = "198.51.100.7"` + "\n" + `weight = 300`, `between 1 and 256`},
	} {
		t.Run(name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testProtoV6ProviderFactories,
				Steps: []resource.TestStep{{
					Config: `
resource "faastic_load_balancer_target" "t" {
  load_balancer_id = "` + mockapi.LoadBalancerID + `"
  ` + tc.body + `
}`,
					ExpectError: regexp.MustCompile(tc.err),
				}},
			})
		})
	}
}
