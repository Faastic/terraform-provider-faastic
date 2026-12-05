// Copyright (c) 2026 faastic bv
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/echoprovider"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/Faastic/terraform-provider-faastic/internal/client"
	"github.com/Faastic/terraform-provider-faastic/internal/mockapi"
)

func k8sConfig(extra, more string) string {
	return `
resource "faastic_kubernetes_cluster" "c" {
  project_id   = "` + mockapi.DefaultProjectID + `"
  name         = "apps"
  product      = "k8s-s"
  zone         = "be-ghe-1"
  billing      = "credit"
  accept_terms = true
` + extra + `
}
` + more
}

func TestKubernetesClusterOnCredit(t *testing.T) {
	m := withMock(t)
	var id string
	token := `
resource "faastic_kubernetes_registry_token" "ci" {
  cluster_id = faastic_kubernetes_cluster.c.id
  name       = "ci"
  days       = 30
}
data "faastic_kubernetes_cluster" "by_name" {
  name       = faastic_kubernetes_cluster.c.name
}
data "faastic_kubernetes_options" "o" {}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if n := m.ServiceCount("kubernetes"); n != 0 {
				return fmt.Errorf("%d clusters left after destroy", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: k8sConfig(`
  api_access       = "list"
  api_access_rules = { "198.51.100.0/24" = "office" }
  maintenance_day  = 2
  maintenance_hour = 4
  volume_limit_gb  = 200
  load_balancer_limit = 1`, token),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "billing", "credit"),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "state", "running"),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "version", "1.33.4"),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "node_count", "3"),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "ingress", "true"),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "api_access", "list"),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "api_access_rules.198.51.100.0/24", "office"),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "maintenance_day", "2"),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "volume_limit_gb", "200"),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "load_balancer_limit", "1"),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "ca_certificate", mockapi.K8sCAPem),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "nodes.#", "4"),
					resource.TestMatchResourceAttr("faastic_kubernetes_cluster.c", "endpoint", regexp.MustCompile(`^https://203\.0\.113\.\d+:6443$`)),
					resource.TestCheckResourceAttr("faastic_kubernetes_registry_token.ci", "scope", "pull"),
					resource.TestMatchResourceAttr("faastic_kubernetes_registry_token.ci", "password", regexp.MustCompile(`^reg-secret-`)),
					resource.TestCheckResourceAttr("data.faastic_kubernetes_cluster.by_name", "upgrades_available.0", "1.34.1"),
					resource.TestCheckResourceAttr("data.faastic_kubernetes_options.o", "default_version", "1.33.4"),
					resource.TestCheckResourceAttr("data.faastic_kubernetes_options.o", "plans.0.slug", "k8s-s"),
					func(s *terraform.State) error {
						id = s.RootModule().Resources["faastic_kubernetes_cluster.c"].Primary.ID
						return nil
					},
				),
			},
			// The order went through the cart on credit, with the cluster's settings.
			{
				Config:   k8sConfig(``, token),
				PlanOnly: true, ExpectNonEmptyPlan: false,
				PreConfig: func() {
					b := m.LastBody("POST cart/checkout")
					items, _ := b["items"].([]any)
					if b["payWith"] != "credit" || len(items) != 1 {
						t.Fatalf("checkout body: %v", b)
					}
					k := items[0].(map[string]any)["kubernetes"].(map[string]any)
					if k["name"] != "apps" || k["apiAccess"] != "list" {
						t.Fatalf("kubernetes item: %v", k)
					}
				},
			},
			// Upgrade, scale, add-ons, hostname and backups in place.
			{
				Config: k8sConfig(`
  version          = "1.34.1"
  node_count       = 5
  cert_manager     = false
  hostname         = "k8s.example.com"
  auto_upgrade     = true
  app_backups = {
    endpoint          = "https://s3.example.com"
    bucket            = "velero"
    access_key_id     = "AKIA1"
    secret_access_key = "s3cret-key"
    keep_days         = 14
  }`, token),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("faastic_kubernetes_cluster.c", plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction("faastic_kubernetes_registry_token.ci", plancheck.ResourceActionNoop),
				}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "version", "1.34.1"),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "node_count", "5"),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "cert_manager", "false"),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "endpoint", "https://k8s.example.com:6443"),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "registry_public_hostname", "registry.k8s.example.com"),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "app_backups.bucket", "velero"),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "app_backups.hour", "2"),
					resource.TestCheckResourceAttr("faastic_kubernetes_cluster.c", "app_backups.keep_days", "14"),
					func(*terraform.State) error {
						if v, n, st, _ := m.K8sCluster(id); v != "1.34.1" || n != 5 || st != "running" {
							return fmt.Errorf("mock cluster: %s %d %s", v, n, st)
						}
						return nil
					},
				),
			},
			// A downgrade is refused at plan time.
			{
				Config:      k8sConfig(`  version = "1.33.4"`, token),
				ExpectError: regexp.MustCompile(`cannot be downgraded`),
				PlanOnly:    true,
			},
			{
				ResourceName: "faastic_kubernetes_cluster.c", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"accept_terms", "zone", "product", "app_backups.secret_access_key"},
				Config: k8sConfig(`
  version          = "1.34.1"
  node_count       = 5
  cert_manager     = false
  hostname         = "k8s.example.com"
  auto_upgrade     = true
  app_backups = {
    endpoint          = "https://s3.example.com"
    bucket            = "velero"
    access_key_id     = "AKIA1"
    secret_access_key = "s3cret-key"
    keep_days         = 14
  }`, token),
			},
			{
				ResourceName: "faastic_kubernetes_registry_token.ci", ImportState: true, ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					r := s.RootModule().Resources["faastic_kubernetes_registry_token.ci"]
					return r.Primary.Attributes["cluster_id"] + "/" + r.Primary.ID, nil
				},
				ImportStateVerifyIgnore: []string{"password", "days"},
			},
		},
	})
}

// A cluster on credit is refused with the shortfall when the balance does
// not cover 24 hours.
func TestKubernetesClusterInsufficientCredit(t *testing.T) {
	m := withMock(t)
	m.SetCreditBalance(0)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      k8sConfig(``, ``),
			ExpectError: regexp.MustCompile(`(?s)Not enough credit.*Top up`),
		}},
	})
	if n := m.ServiceCount("kubernetes"); n != 0 {
		t.Fatalf("%d clusters created without credit", n)
	}
}

// Push tokens can't be created through an API token: refused at plan time.
func TestKubernetesRegistryTokenPullOnly(t *testing.T) {
	withMock(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: k8sConfig(``, `
resource "faastic_kubernetes_registry_token" "ci" {
  cluster_id = faastic_kubernetes_cluster.c.id
  name       = "ci"
  scope      = "push"
}`),
			ExpectError: regexp.MustCompile(`value must be one of`),
			PlanOnly:    true,
		}},
	})
}

// The ephemeral kubeconfig hands host, token and CA to another provider
// without storing them, and is revoked when the run is done.
func TestKubernetesKubeconfigEphemeral(t *testing.T) {
	m := withMock(t)
	var id string
	factories := map[string]func() (tfprotov6.ProviderServer, error){
		"echo": echoprovider.NewProviderServer(),
	}
	for k, v := range testProtoV6ProviderFactories {
		factories[k] = v
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: k8sConfig(``, ``),
				Check: func(s *terraform.State) error {
					id = s.RootModule().Resources["faastic_kubernetes_cluster.c"].Primary.ID
					return nil
				},
			},
			{
				Config: k8sConfig(``, `
ephemeral "faastic_kubernetes_kubeconfig" "kc" {
  cluster_id = faastic_kubernetes_cluster.c.id
  role       = "view"
  hours      = 2
}
provider "echo" {
  data = {
    host  = ephemeral.faastic_kubernetes_kubeconfig.kc.host
    token = ephemeral.faastic_kubernetes_kubeconfig.kc.token
    ca    = ephemeral.faastic_kubernetes_kubeconfig.kc.cluster_ca_certificate
  }
}
resource "echo" "kc" {}`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestMatchResourceAttr("echo.kc", "data.host", regexp.MustCompile(`^https://203\.0\.113\.\d+:6443$`)),
					resource.TestMatchResourceAttr("echo.kc", "data.token", regexp.MustCompile(`^kc-token-`)),
					resource.TestCheckResourceAttr("echo.kc", "data.ca", mockapi.K8sCAPem),
					func(*terraform.State) error {
						if n := m.K8sKubeconfigs(id); n != 0 {
							return fmt.Errorf("%d kubeconfigs left after the run", n)
						}
						if b := m.LastBody("POST services/:id/kubernetes/kubeconfigs"); b["role"] != "view" || b["hours"] != float64(2) {
							return fmt.Errorf("kubeconfig body: %v", b)
						}
						return nil
					},
				),
			},
		},
	})
}

func TestParseKubeconfig(t *testing.T) {
	p := client.ParseKubeconfig("clusters:\n- cluster:\n    server: \"https://k.example:6443\"\n    certificate-authority-data: " +
		"LS0tLS1CRUdJTg==\nusers:\n- user:\n    token: abc\n")
	if p.Server != "https://k.example:6443" || p.CAPem != "-----BEGIN" || p.Token != "abc" {
		t.Fatalf("parsed %+v", p)
	}
}

func TestVersionLess(t *testing.T) {
	for _, c := range []struct {
		a, b string
		less bool
	}{{"1.33.4", "1.34.0", true}, {"1.34.0", "1.33.10", false}, {"1.33.9", "1.33.10", true}, {"1.33.4", "1.33.4", false}} {
		if got := versionLess(c.a, c.b); got != c.less {
			t.Errorf("versionLess(%s, %s) = %v", c.a, c.b, got)
		}
	}
}
