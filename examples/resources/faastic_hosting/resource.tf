data "faastic_project" "default" {
  default = true
}

resource "faastic_hosting" "web" {
  project_id   = data.faastic_project.default.id
  name         = "example.com"
  product      = "web-s"
  billing      = "credit"
  accept_terms = true
  domain       = "example.com"
}

output "hosting_user" {
  value = faastic_hosting.web.username
}
