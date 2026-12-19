output "serve_name" {
  description = "Name of the inference service."
  value       = google_cloud_run_v2_service.this["serve"].name
}

output "admin_name" {
  description = "Name of the admin service."
  value       = google_cloud_run_v2_service.this["admin"].name
}
