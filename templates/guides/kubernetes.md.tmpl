---
page_title: "Kubernetes with the kubernetes and helm providers"
subcategory: ""
description: |-
  Create a cluster and deploy to it in one configuration, without a long-lived credential in the state.
---

# Kubernetes with the kubernetes and helm providers

`faastic_kubernetes_cluster` creates the cluster; the ephemeral resource `faastic_kubernetes_kubeconfig` mints a
short-lived token for each run (Terraform 1.10+ or OpenTofu 1.11+). The token is never written to the plan or the
state and is revoked when the run ends.

```terraform
terraform {
  required_providers {
    faastic    = { source = "faastic/faastic" }
    kubernetes = { source = "hashicorp/kubernetes" }
    helm       = { source = "hashicorp/helm" }
  }
}

data "faastic_project" "default" {
  default = true
}

resource "faastic_kubernetes_cluster" "apps" {
  project_id   = data.faastic_project.default.id
  name         = "apps"
  product      = "k8s-s"
  zone         = "be-ghe-1"
  billing      = "credit"
  accept_terms = true
  node_count   = 3
}

ephemeral "faastic_kubernetes_kubeconfig" "apps" {
  cluster_id = faastic_kubernetes_cluster.apps.id
  role       = "cluster-admin"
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

resource "kubernetes_namespace" "shop" {
  metadata {
    name = "shop"
  }
}
```

On the first apply the cluster does not exist yet, so the `kubernetes` and `helm` providers cannot be configured
while planning. Apply in two steps the first time:

```shell
terraform apply -target=faastic_kubernetes_cluster.apps
terraform apply
```

## Images from the private registry

Create a pull token and give it to the cluster's workloads, or to CI that pulls:

```terraform
resource "faastic_kubernetes_registry_token" "pull" {
  cluster_id = faastic_kubernetes_cluster.apps.id
  name       = "pull"
}

resource "kubernetes_secret" "registry" {
  metadata {
    name      = "faastic-registry"
    namespace = kubernetes_namespace.shop.metadata[0].name
  }
  type = "kubernetes.io/dockerconfigjson"
  data = {
    ".dockerconfigjson" = jsonencode({ auths = { (faastic_kubernetes_cluster.apps.registry_hostname) = {
      username = faastic_kubernetes_registry_token.pull.username
      password = faastic_kubernetes_registry_token.pull.password
    } } })
  }
}
```

Push tokens are created in the portal only.

## Upgrades and scaling

Raise `version` to one in `data.faastic_kubernetes_cluster.<name>.upgrades_available` to upgrade in place (control
plane first, then node by node). Change `node_count` to scale; removed nodes are drained first. With
`auto_upgrade = true`, leave `version` unset or the plan shows patch upgrades as drift.

## Destroying

Destroying a cluster on credit deletes it with its volumes, volume snapshots, dedicated load balancers and its own
private network. Set `app_backups` to keep copies of your apps in your own S3 bucket.
