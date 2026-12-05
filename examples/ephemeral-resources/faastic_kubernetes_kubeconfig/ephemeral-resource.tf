# Terraform 1.10+ / OpenTofu 1.11+. The token is minted for this run only and
# revoked afterwards; it never lands in the plan or the state.
ephemeral "faastic_kubernetes_kubeconfig" "apps" {
  cluster_id = faastic_kubernetes_cluster.apps.id
  role       = "cluster-admin"
  hours      = 1
}

provider "kubernetes" {
  host                   = ephemeral.faastic_kubernetes_kubeconfig.apps.host
  token                  = ephemeral.faastic_kubernetes_kubeconfig.apps.token
  cluster_ca_certificate = ephemeral.faastic_kubernetes_kubeconfig.apps.cluster_ca_certificate
}

provider "helm" {
  kubernetes = {
    host                   = ephemeral.faastic_kubernetes_kubeconfig.apps.host
    token                  = ephemeral.faastic_kubernetes_kubeconfig.apps.token
    cluster_ca_certificate = ephemeral.faastic_kubernetes_kubeconfig.apps.cluster_ca_certificate
  }
}
