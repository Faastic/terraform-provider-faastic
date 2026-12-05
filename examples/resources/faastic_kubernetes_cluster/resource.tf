data "faastic_project" "default" {
  default = true
}

resource "faastic_kubernetes_cluster" "apps" {
  project_id   = data.faastic_project.default.id
  name         = "apps"
  product      = "k8s-s"
  zone         = "be-ghe-1"
  billing      = "credit"
  accept_terms = true

  version    = "1.33.4"
  node_count = 4

  api_access = "list"
  api_access_rules = {
    "198.51.100.0/24" = "office"
  }

  maintenance_day     = 2
  maintenance_hour    = 4
  load_balancer_limit = 1
}

output "kubernetes_endpoint" {
  value = faastic_kubernetes_cluster.apps.endpoint
}
