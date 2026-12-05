data "faastic_services" "web_servers" {
  type   = "vps"
  labels = { role = "web" }
}

output "web_server_ids" {
  value = data.faastic_services.web_servers.services[*].id
}
