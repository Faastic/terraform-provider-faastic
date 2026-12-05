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

# Destroying it deletes the database and all its data.
resource "faastic_database_db" "orders" {
  database_id = faastic_database.orders.id
  name        = "orders"
}
