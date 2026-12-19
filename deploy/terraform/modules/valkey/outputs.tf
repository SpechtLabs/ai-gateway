locals {
  # Valkey has an address for the primary and one for reading from replicas.
  primary = one([
    for connection in flatten(google_memorystore_instance.this.endpoints[*].connections[*].psc_auto_connection) : connection
    if connection.connection_type == "CONNECTION_TYPE_PRIMARY"
  ])
}

output "instance_id" {
  description = "Name of the instance."
  value       = google_memorystore_instance.this.instance_id
}

output "address" {
  description = "Private host and port."
  value       = "${local.primary.ip_address}:${local.primary.port}"
}

output "ca_certificates" {
  description = "PEM certificates that sign the server's certificate. They are public."
  value       = join("\n", flatten([for ca in google_memorystore_instance.this.managed_server_ca : [for chain in ca.ca_certs : chain.certificates]]))
}
