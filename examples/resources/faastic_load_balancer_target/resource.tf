data "faastic_load_balancer" "web" {
  name = "lb-1"
}

data "faastic_services" "web" {
  type   = "vps"
  labels = { role = "web" }
}

# Every web server behind the load balancer.
resource "faastic_load_balancer_target" "web" {
  count            = length(data.faastic_services.web.services)
  load_balancer_id = data.faastic_load_balancer.web.id
  server_id        = data.faastic_services.web.services[count.index].id
}

# An address outside Faastic, drained (receives no traffic).
resource "faastic_load_balancer_target" "external" {
  load_balancer_id = data.faastic_load_balancer.web.id
  ip               = "198.51.100.7"
  weight           = 2
  enabled          = false
}
