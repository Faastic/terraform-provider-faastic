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

func databaseConfig(db, extra string) string {
	return `
resource "faastic_private_network" "n" {
  name = "data"
  cidr = "10.40.0.0/24"
}
resource "faastic_database" "pg" {
  project_id   = "` + mockapi.DefaultProjectID + `"
  name         = "orders-db"
  product      = "pg-s1"
  zone         = "be-ghe-1"
  billing      = "credit"
  accept_terms = true
  network_id   = faastic_private_network.n.id
` + db + `
}
` + extra
}

func TestDatabaseOnCredit(t *testing.T) {
	m := withMock(t)
	users := `
resource "faastic_database_user" "app" {
  database_id      = faastic_database.pg.id
  name             = "app"
  role             = "readwrite"
  password_version = %d
}
resource "faastic_database_db" "orders" {
  database_id = faastic_database.pg.id
  name        = "orders"
}
data "faastic_database_connection" "c" {
  database_id = faastic_database.pg.id
}
data "faastic_database_admin_credentials" "a" {
  database_id = faastic_database.pg.id
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if n := m.ServiceCount("database"); n != 0 {
				return fmt.Errorf("%d databases left after destroy", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: databaseConfig(`
  public_access    = true
  allowed_cidrs    = ["198.51.100.0/24"]
  maintenance_day  = 2
  maintenance_hour = 4
  backup_keep_daily = 14
  parameters       = { work_mem = "64", jit = "false" }
  storage_gb       = 30
  labels           = { team = "orders" }`, fmt.Sprintf(users, 1)),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_database.pg", "engine", "postgres"),
					resource.TestCheckResourceAttr("faastic_database.pg", "version", "18"),
					resource.TestCheckResourceAttr("faastic_database.pg", "billing", "credit"),
					resource.TestCheckResourceAttr("faastic_database.pg", "state", "available"),
					resource.TestCheckResourceAttr("faastic_database.pg", "host", "10.40.0.50"),
					resource.TestCheckResourceAttr("faastic_database.pg", "port", "5432"),
					resource.TestCheckResourceAttr("faastic_database.pg", "public_address", "198.51.100.100"),
					resource.TestCheckResourceAttr("faastic_database.pg", "allowed_cidrs.0", "198.51.100.0/24"),
					resource.TestCheckResourceAttr("faastic_database.pg", "maintenance_day", "2"),
					resource.TestCheckResourceAttr("faastic_database.pg", "backup_hour", "2"),
					resource.TestCheckResourceAttr("faastic_database.pg", "backup_keep_daily", "14"),
					resource.TestCheckResourceAttr("faastic_database.pg", "parameters.work_mem", "64"),
					resource.TestCheckResourceAttr("faastic_database.pg", "parameters.jit", "false"),
					resource.TestCheckResourceAttr("faastic_database.pg", "storage_gb", "30"),
					resource.TestCheckResourceAttrSet("faastic_database.pg", "ca_certificate"),
					resource.TestCheckResourceAttr("faastic_database_user.app", "password", "pw-app-1"),
					resource.TestCheckResourceAttr("faastic_database_db.orders", "size_bytes", "8192"),
					resource.TestCheckResourceAttr("data.faastic_database_connection.c", "private.lines.0.value", "postgres://faastic_admin:PASSWORD@10.40.0.50:5432/"),
					resource.TestCheckResourceAttr("data.faastic_database_admin_credentials.a", "username", "faastic_admin"),
					func(*terraform.State) error {
						b := m.LastBody("POST orders")
						if b["productSlug"] != "pg-s1" || b["networkId"] == nil || b["payWith"] != "credit" {
							return fmt.Errorf("order body %v", b)
						}
						return nil
					},
				),
			},
			{
				// Day 2: a parameter reset, another changed, storage grown, the password rotated.
				Config: databaseConfig(`
  public_access    = true
  allowed_cidrs    = ["198.51.100.0/24"]
  parameters       = { work_mem = "128" }
  storage_gb       = 40`, fmt.Sprintf(users, 2)),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("faastic_database.pg", plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction("faastic_database_user.app", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_database.pg", "parameters.%", "1"),
					resource.TestCheckResourceAttr("faastic_database.pg", "parameters.work_mem", "128"),
					resource.TestCheckResourceAttr("faastic_database.pg", "storage_gb", "40"),
					resource.TestCheckResourceAttr("faastic_database.pg", "maintenance_day", "2"),
					resource.TestCheckResourceAttr("faastic_database_user.app", "password", "pw-app-2"),
				),
			},
			{
				ResourceName: "faastic_database.pg", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"accept_terms", "zone", "product"},
			},
			{
				ResourceName: "faastic_database_user.app", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"password", "password_version"},
			},
			{ResourceName: "faastic_database_db.orders", ImportState: true, ImportStateVerify: true},
			{
				Config:      databaseConfig(`storage_gb = 20`, fmt.Sprintf(users, 2)),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Storage cannot shrink`),
			},
			{
				Config:      databaseConfig(`storage_gb = 45`, fmt.Sprintf(users, 2)),
				ExpectError: regexp.MustCompile(`Storage comes in units`),
			},
		},
	})
}

func TestDatabaseInsufficientCredit(t *testing.T) {
	m := withMock(t)
	m.SetCreditBalance(100_000)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      databaseConfig(``, ``),
			ExpectError: regexp.MustCompile(`(?s)Insufficient credit.*managed database orders-db`),
		}},
	})
	if n := m.ServiceCount("database"); n != 0 {
		t.Fatalf("a refused order left %d databases", n)
	}
}

func TestValkeyMode(t *testing.T) {
	m := withMock(t)
	cfg := `
resource "faastic_database" "cache" {
  project_id   = "` + mockapi.DefaultProjectID + `"
  name         = "cache"
  product      = "valkey-s1"
  zone         = "be-ghe-1"
  billing      = "postpaid"
  accept_terms = true
  mode         = "%s"
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				PreConfig: func() { m.SetPostpaid(true, false) },
				Config:    fmt.Sprintf(cfg, "cache"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_database.cache", "engine", "valkey"),
					resource.TestCheckResourceAttr("faastic_database.cache", "mode", "cache"),
					resource.TestCheckNoResourceAttr("faastic_database.cache", "network_id"),
				),
			},
			{
				Config: fmt.Sprintf(cfg, "durable"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("faastic_database.cache", plancheck.ResourceActionDestroyBeforeCreate),
				}},
			},
		},
	})
}

func TestS3Storage(t *testing.T) {
	m := withMock(t)
	cfg := `
resource "faastic_s3_storage" "assets" {
  project_id   = "` + mockapi.DefaultProjectID + `"
  name         = "assets"
  product      = "s3-250"
  zone         = "be-ghe-1"
  billing      = "credit"
  accept_terms = true
  public_access = true
}
resource "faastic_database_db" "bucket" {
  database_id = faastic_s3_storage.assets.id
  name        = "assets-prod"
  max_size_gb = 50
}
resource "faastic_database_user" "uploader" {
  database_id = faastic_s3_storage.assets.id
  name        = "uploader"
  role        = "readwrite"
  scope       = jsonencode({ buckets = { "assets-prod" = ["read", "write"] } })
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_s3_storage.assets", "port", "3900"),
					resource.TestCheckResourceAttr("faastic_s3_storage.assets", "region", "be-ghe-1"),
					resource.TestCheckResourceAttrSet("faastic_s3_storage.assets", "access_key_id"),
					resource.TestCheckResourceAttrSet("faastic_s3_storage.assets", "secret_access_key"),
					resource.TestCheckResourceAttr("faastic_s3_storage.assets", "allowed_cidrs.#", "0"),
					resource.TestCheckResourceAttrSet("faastic_database_user.uploader", "access_key_id"),
					func(*terraform.State) error {
						b := m.LastBody("POST services/:id/data/databases")
						if b["maxSizeGb"] != 50.0 {
							return fmt.Errorf("bucket body %v", b)
						}
						return nil
					},
				),
			},
			{Config: cfg, PlanOnly: true},
			{
				ResourceName: "faastic_s3_storage.assets", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"accept_terms", "zone", "product"},
			},
		},
	})
}

func TestLoadBalancerOnCredit(t *testing.T) {
	m := withMock(t)
	cfg := `
resource "faastic_load_balancer" "lb" {
  project_id   = "` + mockapi.DefaultProjectID + `"
  name         = "edge"
  product      = "lb-s1"
  zone         = "be-ghe-1"
  billing      = "credit"
  accept_terms = true
  algorithm    = "%s"
}
resource "faastic_load_balancer_service" "http" {
  load_balancer_id = faastic_load_balancer.lb.id
  protocol         = "http"
  listen_port      = 80
  destination_port = 8080
}
resource "faastic_load_balancer_target" "web" {
  load_balancer_id = faastic_load_balancer.lb.id
  server_id        = "` + mockapi.ServerID + `"
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if n := m.ServiceCount("load_balancer"); n != 1 {
				return fmt.Errorf("%d load balancers left after destroy, want the seeded one", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(cfg, "least_connections"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("faastic_load_balancer.lb", "algorithm", "least_connections"),
					resource.TestCheckResourceAttrSet("faastic_load_balancer.lb", "ipv4_address"),
					resource.TestCheckResourceAttr("faastic_load_balancer.lb", "in_sync", "true"),
					resource.TestCheckResourceAttr("faastic_load_balancer.lb", "product", "lb-s1"),
				),
			},
			{
				Config: fmt.Sprintf(cfg, "source_ip"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("faastic_load_balancer.lb", plancheck.ResourceActionUpdate),
				}},
				Check: resource.TestCheckResourceAttr("faastic_load_balancer.lb", "algorithm", "source_ip"),
			},
			{
				ResourceName: "faastic_load_balancer.lb", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"accept_terms", "zone"},
			},
		},
	})
}

// The seeded load balancer is on a subscription: import and manage it, never destroy.
func TestLoadBalancerSubscriptionImport(t *testing.T) {
	withMock(t)
	cfg := `
import {
  to = faastic_load_balancer.lb
  id = "` + mockapi.LoadBalancerID + `"
}
resource "faastic_load_balancer" "lb" {
  project_id = "` + mockapi.DefaultProjectID + `"
  name       = "lb-1"
  product    = "lb-s1"
  zone       = "be-ghe-1"
  billing    = "subscription"
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg, Check: resource.TestCheckResourceAttr("faastic_load_balancer.lb", "billing", "subscription")},
			{Config: `# nothing`, PlanOnly: true, ExpectError: regexp.MustCompile(`Subscription service cannot be destroyed`)},
			{Config: `
removed {
  from = faastic_load_balancer.lb
  lifecycle { destroy = false }
}`},
		},
	})
}
