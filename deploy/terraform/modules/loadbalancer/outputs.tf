output "ip_address" {
  description = "Address of the load balancer."
  value       = google_compute_global_address.this.address
}

output "dns_authorizations" {
  description = "Records that prove ownership of the host names."
  value       = { for key, authorization in google_certificate_manager_dns_authorization.this : key => authorization.dns_resource_record }
}
