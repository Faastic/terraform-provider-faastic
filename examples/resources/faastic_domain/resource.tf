resource "faastic_domain_contact" "owner" {
  first_name = "Ada"
  last_name  = "Lovelace"
  email      = "ada@example.com"
  phone      = "+32.123456789"
  street     = "Main Street"
  number     = "1"
  zipcode    = "9000"
  city       = "Ghent"
  country    = "BE"
}

# Registered on prepaid credit: the price for one year is deducted at once.
resource "faastic_domain" "shop" {
  name                  = "shop-example.be"
  billing               = "credit"
  accept_terms          = true
  registrant_contact_id = faastic_domain_contact.owner.id
  use_faastic_dns       = true
  transfer_lock         = true
}
