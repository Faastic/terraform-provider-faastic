data "faastic_project" "default" {
  default = true
}

resource "faastic_s3_storage" "assets" {
  project_id    = data.faastic_project.default.id
  name          = "assets"
  product       = "s3-250"
  zone          = "be-ghe-1"
  billing       = "credit"
  accept_terms  = true
  public_access = true
}

# A bucket with a quota, and an access key that can only use that bucket.
resource "faastic_database_db" "public" {
  database_id = faastic_s3_storage.assets.id
  name        = "assets-public"
  max_size_gb = 100
}

resource "faastic_database_user" "uploader" {
  database_id = faastic_s3_storage.assets.id
  name        = "uploader"
  role        = "readwrite"
  scope       = jsonencode({ buckets = { (faastic_database_db.public.name) = ["read", "write"] } })
}

output "s3_endpoint" {
  value = "https://${faastic_s3_storage.assets.host}:${faastic_s3_storage.assets.port}"
}
