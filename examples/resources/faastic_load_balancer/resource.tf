data "faastic_project" "default" {
  default = true
}

resource "faastic_load_balancer" "edge" {
  project_id   = data.faastic_project.default.id
  name         = "edge"
  product      = "lb-s1"
  zone         = "be-ghe-1"
  billing      = "credit"
  accept_terms = true
  algorithm    = "least_connections"
}

resource "faastic_load_balancer_service" "http" {
  load_balancer_id = faastic_load_balancer.edge.id
  protocol         = "http"
  listen_port      = 80
  destination_port = 8080
}

output "edge_ipv4" {
  value = faastic_load_balancer.edge.ipv4_address
}
