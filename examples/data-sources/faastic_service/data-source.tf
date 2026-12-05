data "faastic_services" "servers" {
  type = "vps"
}

data "faastic_service" "first" {
  id = data.faastic_services.servers.services[0].id
}
