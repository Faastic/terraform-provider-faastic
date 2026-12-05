resource "faastic_domain_contact" "owner" {
  label        = "Company owner"
  first_name   = "Ada"
  last_name    = "Peeters"
  company_name = "Example BV"
  email        = "hostmaster@example.com"
  phone        = "+32.92345678"
  street       = "Korenmarkt"
  number       = "1"
  zipcode      = "9000"
  city         = "Gent"
  country      = "BE"
}
