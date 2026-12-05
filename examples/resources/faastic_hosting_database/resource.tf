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

variable "db_password" {
  type      = string
  sensitive = true
  # Set it with TF_VAR_db_password; this default is for the example only.
  default = "example-only-Pa55word"
}

resource "faastic_hosting_database" "shop" {
  hosting_id = faastic_hosting.web.id
  name       = "shop"
  type       = "mysql"
  password   = var.db_password
}

output "shop_database" {
  value = faastic_hosting_database.shop.full_name
}
