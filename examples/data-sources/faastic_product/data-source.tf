data "faastic_product" "vps_s2" {
  name = "VPS S2"
  type = "vps"
}

output "monthly_price_eur" {
  value = [for p in data.faastic_product.vps_s2.prices : p.amount_cents / 100 if p.period == "monthly"][0]
}
