package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
	"github.com/Faastic/terraform-provider-faastic/internal/mockapi"
)

// Platform PR #136: rename in place, plan change on credit, reverse DNS as a
// recorded request, load balancers on a private network, managed listeners.

func TestServerRenameAndPlanChangeOnCredit(t *testing.T) {
	m := withMock(t)
	cfg := func(name, product string) string {
		return regexp.MustCompile(`"vps-s2"`).ReplaceAllString(
			regexp.MustCompile(`"app-1.example.com"`).ReplaceAllString(serverConfig(``), `"`+name+`"`), `"`+product+`"`)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				// The API's label is "VPS S2 · app-1.example.com"; name is the service's own name.
				Config: cfg("app-1.example.com", "vps-s2"),
				Check:  resource.TestCheckResourceAttr("faastic_server.s", "name", "app-1.example.com"),
			},
			{
				Config: cfg("app-2.example.com", "vps-s2"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_server.s", "name", "app-2.example.com"),
					checkCount(m, "PUT services/:id/name", 1),
					checkCount(m, "POST orders", 1),
				),
			},
			{
				// An upgrade without 24 hours of the new rate in credit is refused, nothing changes.
				PreConfig:   func() { m.SetCreditBalance(0) },
				Config:      cfg("app-2.example.com", "vps-s4"),
				ExpectError: regexp.MustCompile(`Insufficient credit`),
			},
			{
				PreConfig: func() { m.SetCreditBalance(100_000_000) },
				Config:    cfg("app-2.example.com", "vps-s4"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_server.s", "product", "vps-s4"),
					resource.TestCheckResourceAttr("faastic_server.s", "product_id", mockapi.ProductVPS4ID),
					checkCount(m, "POST subscriptions/:id/change-plan", 2),
					checkCount(m, "POST orders", 1), // changed in place, not replaced
				),
			},
		},
	})
}

func TestServerPostpaidPlanChangeOverLimit(t *testing.T) {
	m := withMock(t)
	m.SetPostpaid(true, false)
	cfg := func(product string) string {
		return regexp.MustCompile(`"vps-s2"`).ReplaceAllString(
			regexp.MustCompile(`"credit"`).ReplaceAllString(serverConfig(``), `"postpaid"`), `"`+product+`"`)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg("vps-s2")},
			{
				PreConfig:   func() { m.SetPostpaid(true, true) },
				Config:      cfg("vps-s4"),
				ExpectError: regexp.MustCompile(`Post-pay limit reached`),
			},
		},
	})
}

func TestServerSubscriptionPlanChangeRefused(t *testing.T) {
	m := withMock(t)
	imp := `
import {
  to = faastic_server.web
  id = "` + mockapi.ServerID + `"
}
resource "faastic_server" "web" {
  project_id = "` + mockapi.DefaultProjectID + `"
  name       = "web-1.example.com"
  product    = "%s"
  zone       = "be-ghe-1"
  image      = "ubuntu-24.04"
  billing    = "subscription"
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      fmt.Sprintf(imp, "vps-s4"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Plan change of a subscription`),
			},
		},
	})
	if n := m.Count("POST subscriptions/:id/change-plan"); n != 0 {
		t.Fatalf("a subscription plan change was sent %d times", n)
	}
}

func TestServerReverseDNSRequest(t *testing.T) {
	m := withMock(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				// Another spelling of the same name: no change after the request is recorded.
				Config: serverConfig(`  reverse_dns = "Mail.Example.com."`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_server.s", "reverse_dns", "Mail.Example.com."),
					resource.TestCheckResourceAttr("faastic_server.s", "reverse_dns_current", "mail.example.com"),
					checkCount(m, "rdns ticket", 1),
				),
			},
			{
				Config: serverConfig(`  reverse_dns = "mx.example.com"`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_server.s", "reverse_dns_current", "mx.example.com"),
					checkCount(m, "rdns ticket", 2),
				),
			},
			{
				Config:      serverConfig(`  reverse_dns = "not a host"`),
				ExpectError: regexp.MustCompile(`full host name`),
			},
		},
	})
}

func TestLoadBalancerOnPrivateNetworkAndRename(t *testing.T) {
	m := withMock(t)
	cfg := func(name string) string {
		return `
resource "faastic_private_network" "n" {
  name = "backend"
  cidr = "10.20.0.0/24"
}
resource "faastic_load_balancer" "lb" {
  project_id         = "` + mockapi.DefaultProjectID + `"
  name               = "` + name + `"
  product            = "lb-s1"
  zone               = "be-ghe-1"
  billing            = "credit"
  accept_terms       = true
  private_network_id = faastic_private_network.n.id
}`
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg("edge"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair("faastic_load_balancer.lb", "private_network_id", "faastic_private_network.n", "id"),
					resource.TestMatchResourceAttr("faastic_load_balancer.lb", "private_address", regexp.MustCompile(`^10\.20\.0\.\d+$`)),
					resource.TestCheckResourceAttr("faastic_load_balancer.lb", "name", "edge"),
				),
			},
			{
				Config: cfg("edge-2"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_load_balancer.lb", "name", "edge-2"),
					checkCount(m, "PUT services/:id/name", 1),
					checkCount(m, "POST orders", 1),
				),
			},
		},
	})
}

func TestManagedListenerRefusalFrom409(t *testing.T) {
	var diags diag.Diagnostics
	err := &client.APIError{Status: 409, Code: client.CodeConflict, Details: map[string]any{"reason": client.CodeManagedByKubernetes}}
	if !managedRefusal(&diags, "l-1", err) || !diags.HasError() || diags[0].Summary() != "Listener managed by Kubernetes" {
		t.Fatalf("a 409 managed_by_kubernetes must give the managed-listener error, got %v", diags)
	}
	var other diag.Diagnostics
	if managedRefusal(&other, "l-1", &client.APIError{Status: 409, Code: client.CodeConflict}) || other.HasError() {
		t.Fatal("another 409 is not a managed-listener refusal")
	}
}
