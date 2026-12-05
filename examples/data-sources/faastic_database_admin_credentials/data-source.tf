data "faastic_project" "default" {
  default = true
}

resource "faastic_database" "orders" {
  project_id   = data.faastic_project.default.id
  name         = "orders-db"
  product      = "pg-s1"
  zone         = "be-ghe-1"
  billing      = "credit"
  accept_terms = true
}

# The admin password ends up in the state (sensitive). Prefer a
# faastic_database_user with a narrower role for applications.
data "faastic_database_admin_credentials" "orders" {
  database_id = faastic_database.orders.id
}

output "orders_admin_user" {
  value = data.faastic_database_admin_credentials.orders.username
}
