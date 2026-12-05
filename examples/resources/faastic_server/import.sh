# Import by <service_uuid>. A server on a subscription can be managed (power,
# SSH keys, IPv6, labels, protection) but is never destroyed by Terraform.
terraform import faastic_server.web 0b6c1a2e-4444-4000-8000-000000000004
