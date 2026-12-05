# A free Let's Encrypt certificate. Each domain must be in your account
# (DNS or Domains) or point at one of your load balancers.
resource "faastic_load_balancer_certificate" "www" {
  name    = "www"
  type    = "managed"
  domains = ["www.example.com", "example.com"]
}

# Your own certificate:
#
# resource "faastic_load_balancer_certificate" "own" {
#   name        = "own"
#   type        = "uploaded"
#   certificate = file("${path.module}/tls/fullchain.pem")
#   private_key = file("${path.module}/tls/privkey.pem")
# }
