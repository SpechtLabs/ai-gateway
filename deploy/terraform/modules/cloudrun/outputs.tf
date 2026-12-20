output "serve_name" {
  description = "Name of the inference service."
  value       = google_cloud_run_v2_service.this["serve"].name
}

output "admin_name" {
  description = "Name of the admin service."
  value       = google_cloud_run_v2_service.this["admin"].name
}

output "valkey_ca_reference" {
  description = "The value of `state.redis.ca`: the mounted file with Valkey's CA."
  value       = local.valkey_ca
}

output "database_ca_reference" {
  description = "The value of `store.postgres.ca`: the secret with the database's CA."
  value       = "gcp-sm://${var.project_id}/${google_secret_manager_secret.database_ca.secret_id}"
}

output "environment_names" {
  description = "Names of the environment variables each role gets, by role."
  value       = { for role, variables in local.environments : role => keys(variables) }
}
