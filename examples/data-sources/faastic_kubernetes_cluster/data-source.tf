data "faastic_kubernetes_cluster" "apps" {
  name = "apps"
}

output "apps_upgrades" {
  value = data.faastic_kubernetes_cluster.apps.upgrades_available
}
