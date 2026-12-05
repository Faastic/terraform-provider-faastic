data "faastic_kubernetes_options" "k8s" {}

output "kubernetes_default_version" {
  value = data.faastic_kubernetes_options.k8s.default_version
}

output "kubernetes_plans" {
  value = [for p in data.faastic_kubernetes_options.k8s.plans : "${p.slug}: ${p.included_nodes}-${p.max_nodes} nodes"]
}
