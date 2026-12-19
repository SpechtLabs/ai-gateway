output "network_id" {
  description = "The VPC."
  value       = google_compute_network.this.id
}

output "subnet_id" {
  description = "The subnet of the containers."
  value       = google_compute_subnetwork.this.id
}

output "private_services_connection" {
  description = "Postgres can only be created after this exists."
  value       = google_service_networking_connection.private_services.id
}

output "valkey_connection_policy" {
  description = "Valkey can only be created after this exists."
  value       = google_network_connectivity_service_connection_policy.valkey.id
}
