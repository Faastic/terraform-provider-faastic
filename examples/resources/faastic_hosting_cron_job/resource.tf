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

resource "faastic_hosting_cron_job" "cleanup" {
  hosting_id = faastic_hosting.web.id
  minute     = "15"
  hour       = "3"
  command    = "php /home/${faastic_hosting.web.username}/web/example.com/public_html/cron.php"
}
