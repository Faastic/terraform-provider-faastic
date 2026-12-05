data "faastic_load_balancer" "web" {
  name = "lb-1"
}

resource "faastic_load_balancer_certificate" "www" {
  name    = "www"
  type    = "managed"
  domains = ["www.example.com"]
}

# HTTPS on 443 to port 8080 on the targets, with a redirect from port 80.
resource "faastic_load_balancer_service" "https" {
  load_balancer_id = data.faastic_load_balancer.web.id
  protocol         = "https"
  listen_port      = 443
  destination_port = 8080
  http_redirect    = true
  certificate_ids  = [faastic_load_balancer_certificate.www.id]

  health_check = {
    path          = "/healthz"
    interval      = 5
    expect_status = "2xx"
  }
}

# Plain TCP, e.g. for a database or mail.
resource "faastic_load_balancer_service" "smtp" {
  load_balancer_id = data.faastic_load_balancer.web.id
  protocol         = "tcp"
  listen_port      = 25
  proxy_protocol   = true
}
