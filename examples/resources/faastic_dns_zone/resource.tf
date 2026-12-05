# The domain must be registered with Faastic.
resource "faastic_dns_zone" "example" {
  name   = "example.com"
  dnssec = true
}
