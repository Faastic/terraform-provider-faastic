resource "faastic_private_network" "backend" {
  name = "backend"
  cidr = "10.20.0.0/24"
}

# Every server labelled role=web joins the network.
data "faastic_services" "web" {
  type   = "vps"
  labels = { role = "web" }
}

resource "faastic_private_network_attachment" "web" {
  count      = length(data.faastic_services.web.services)
  network_id = faastic_private_network.backend.id
  service_id = data.faastic_services.web.services[count.index].id
}

output "web_addresses" {
  value = faastic_private_network_attachment.web[*].address
}
