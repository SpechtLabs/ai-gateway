output "ip_address" {
  description = "Address of the load balancer."
  value       = google_compute_global_address.this.address
}

output "dns_authorizations" {
  description = "Records that prove ownership of the host names."
  value       = { for key, authorization in google_certificate_manager_dns_authorization.this : key => authorization.dns_resource_record }
}

output "scim_rules" {
  description = "Host names whose `/scim/v2` goes to the provisioning backend."
  value = var.scim.enabled ? [
    for matcher in google_compute_url_map.this.path_matcher : matcher.name
    if anytrue([for rule in matcher.path_rule : contains(rule.paths, "/scim/v2")])
  ] : []
}
