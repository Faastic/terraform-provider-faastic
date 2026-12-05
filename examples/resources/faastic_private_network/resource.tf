resource "faastic_private_network" "backend" {
  name = "backend"
  cidr = "10.20.0.0/24"
}
