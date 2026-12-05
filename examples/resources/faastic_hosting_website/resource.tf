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

resource "faastic_hosting_website" "shop" {
  hosting_id  = faastic_hosting.web.id
  domain      = "shop.example.com"
  aliases     = ["store.example.com"]
  php_version = "8.3"
}

# The account's main domain already has a website: import it to manage it.
# import {
#   to = faastic_hosting_website.main
#   id = "${faastic_hosting.web.id}/example.com"
# }
