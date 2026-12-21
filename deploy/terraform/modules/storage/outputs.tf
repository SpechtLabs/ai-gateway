output "buckets" {
  description = "Bucket names."
  value       = { for key, bucket in google_storage_bucket.this : key => bucket.name }
}

output "sealing_kms_key" {
  description = "Key that encrypts the sealing keys."
  value       = google_kms_crypto_key.sealing.id
}

output "secret_references" {
  description = "How the config refers to each secret."
  value       = { for key, secret in google_secret_manager_secret.this : key => "gcp-sm://${var.project_id}/${secret.secret_id}" }
}

output "sealing_members" {
  description = "Roles that may use the key that protects the sealing keys."
  value       = keys(google_kms_crypto_key_iam_member.this)
}
