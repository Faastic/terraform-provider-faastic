data "faastic_services" "web" {
  type   = "vps"
  labels = { role = "web" }
}

# The password is stored in the state (sensitive). Prefer SSH keys.
data "faastic_server_credentials" "web" {
  server_id = data.faastic_services.web.services[0].id
}

output "web_login" {
  value = data.faastic_server_credentials.web.username
}
