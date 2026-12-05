resource "faastic_firewall" "web" {
  name = "web"
  rules = [
    { action = "ACCEPT", protocol = "tcp", port = "443" },
    { action = "DROP" },
  ]
}

data "faastic_services" "web" {
  type   = "vps"
  labels = { role = "web" }
}

resource "faastic_firewall_attachment" "web" {
  count       = length(data.faastic_services.web.services)
  firewall_id = faastic_firewall.web.id
  service_id  = data.faastic_services.web.services[count.index].id
}
