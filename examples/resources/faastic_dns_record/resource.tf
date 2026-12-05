resource "faastic_dns_zone" "example" {
  name = "example.com"
}

resource "faastic_dns_record" "www" {
  zone_id = faastic_dns_zone.example.id
  name    = "www"
  type    = "A"
  content = "203.0.113.10"
  ttl     = 300
}

resource "faastic_dns_record" "mail" {
  zone_id  = faastic_dns_zone.example.id
  name     = "@"
  type     = "MX"
  content  = "mail.example.com"
  priority = 10
}

resource "faastic_dns_record" "spf" {
  zone_id = faastic_dns_zone.example.id
  name    = "@"
  type    = "TXT"
  content = "v=spf1 mx -all"
}
