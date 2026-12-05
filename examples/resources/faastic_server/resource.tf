data "faastic_project" "default" {
  default = true
}

# A server on prepaid credit, billed per hour. Terraform waits until it runs.
resource "faastic_server" "web" {
  project_id   = data.faastic_project.default.id
  name         = "web-3.example.com"
  product      = "vps-s2"
  zone         = "be-ghe-1"
  image        = "ubuntu-24.04"
  billing      = "credit"
  accept_terms = true

  ssh_keys = ["ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleKeyOnlyForDocs admin@example.com"]
  ipv6     = true
  labels   = { role = "web" }

  rebuild_protection = true
}

output "web_ipv4" {
  value = faastic_server.web.ipv4_address
}
