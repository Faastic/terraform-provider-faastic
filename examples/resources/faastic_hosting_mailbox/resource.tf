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

variable "mailbox_password" {
  type      = string
  sensitive = true
  # Set it with TF_VAR_mailbox_password; this default is for the example only.
  default = "example-only-Pa55word"
}

resource "faastic_hosting_mailbox" "info" {
  hosting_id = faastic_hosting.web.id
  domain     = faastic_hosting_mail_domain.org.domain
  account    = "info"
  password   = var.mailbox_password
  quota_mb   = 2048
  forwards   = ["team@example.net"]
}
