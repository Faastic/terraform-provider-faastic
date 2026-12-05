data "faastic_zones" "all" {}

output "zone_slugs" {
  value = data.faastic_zones.all.zones[*].slug
}
