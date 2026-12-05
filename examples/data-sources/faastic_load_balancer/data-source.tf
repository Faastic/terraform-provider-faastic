data "faastic_load_balancer" "web" {
  name = "lb-1"
}

output "lb_ipv4" {
  value = data.faastic_load_balancer.web.ipv4_address
}

output "lb_in_sync" {
  value = data.faastic_load_balancer.web.in_sync
}
