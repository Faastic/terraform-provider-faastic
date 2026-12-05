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

# Ready-made URIs with PASSWORD as a placeholder: nothing secret is stored.
data "faastic_database_connection" "orders" {
  database_id = faastic_database.orders.id
}

output "orders_uri" {
  value = data.faastic_database_connection.orders.public != null ? data.faastic_database_connection.orders.public.lines[0].value : null
}
