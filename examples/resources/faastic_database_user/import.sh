# Import by <service_uuid>/<user_name>. The password stays unknown to Terraform
# until the next rotation (bump password_version).
terraform import faastic_database_user.app 0b6c1a2e-5555-4000-8000-000000000005/orders_app
