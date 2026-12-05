terraform {
  required_version = ">= 1.5"
  required_providers {
    faastic = {
      source  = "faastic/faastic"
      version = "~> 0.1"
    }
  }
}

# Reads FAASTIC_TOKEN and, optionally, FAASTIC_ENDPOINT from the environment.
provider "faastic" {
  # Optional guard: refuse to run with a token of another organization.
  # organization_id = "0b6c1a2e-..."
}
