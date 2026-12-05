data "faastic_project" "default" {
  default = true
}

resource "faastic_private_network" "backend" {
  name = "backend"
  cidr = "10.20.0.0/24"
}

# PostgreSQL on prepaid credit, billed per hour, reachable on the private network.
resource "faastic_database" "orders" {
  project_id   = data.faastic_project.default.id
  name         = "orders-db"
  product      = "pg-s1"
  zone         = "be-ghe-1"
  billing      = "credit"
  accept_terms = true
  network_id   = faastic_private_network.backend.id

  maintenance_day   = 0
  maintenance_hour  = 3
  backup_keep_daily = 14
  parameters        = { work_mem = "64" }
}

output "orders_db_host" {
  value = "${faastic_database.orders.host}:${faastic_database.orders.port}"
}
