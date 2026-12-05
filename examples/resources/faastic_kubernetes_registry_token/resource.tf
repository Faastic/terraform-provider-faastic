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
}

# A pull token for the image pulls of a CI runner or another cluster.
resource "faastic_kubernetes_registry_token" "ci" {
  cluster_id = faastic_kubernetes_cluster.apps.id
  name       = "ci"
  days       = 90
}

output "registry_login" {
  value = "docker login ${faastic_kubernetes_cluster.apps.registry_hostname} -u ${faastic_kubernetes_registry_token.ci.username}"
}
