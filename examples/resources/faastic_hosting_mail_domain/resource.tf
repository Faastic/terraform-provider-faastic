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

resource "faastic_hosting_mail_domain" "org" {
  hosting_id = faastic_hosting.web.id
  domain     = "example.org"
  antispam   = true
  dkim       = true
}

# Publish what the domain needs when its zone is elsewhere.
output "mail_dns_records" {
  value = faastic_hosting_mail_domain.org.dns_records
}
