output "load_balancer_ip" {
  description = "Point the host names here."
  value       = one(module.loadbalancer[*].ip_address)
}

output "dns_authorizations" {
  description = "CNAME records that prove you own the host names. The certificates wait for them."
  value       = one(module.loadbalancer[*].dns_authorizations)
}

output "google_subjects" {
  description = "Numeric IDs of the service accounts. deploy/terraform/aws and deploy/terraform/azure trust exactly these."
  value       = module.identity.unique_ids
}

output "service_accounts" {
  description = "Email addresses of the service accounts, by role."
  value       = module.identity.emails
}

output "config_values" {
  description = "Values for the gateway's config file."
  value = {
    "state.redis.address" = module.valkey.address
    "state.redis.tls"     = true
    # On Kubernetes, the file that holds valkey_ca_certificates and a file or
    # secret that holds database_ca_certificate.
    "state.redis.ca" = one(module.cloudrun[*].valkey_ca_reference)
    # The instance takes IAM sign-in only, so there is no password to keep.
    "state.redis.password"    = "gcp-iam://"
    "store.postgres.password" = "gcp-iam://"
    "store.postgres.address"  = module.database.address
    "store.postgres.tls"      = "verify-ca"
    "store.postgres.ca"       = one(module.cloudrun[*].database_ca_reference)
    "store.postgres.database" = module.database.database
    "store.postgres.username" = module.database.usernames
    "sealing.keys[].kmsKey"   = module.storage.sealing_kms_key
    secrets                   = module.storage.secret_references
  }
}

output "buckets" {
  description = "Buckets for the config, the policies and the user limits."
  value       = module.storage.buckets
}

output "image_repository" {
  description = "Use this instead of ghcr.io when the mirror is on."
  value       = one(module.registry[*].repository)
}

output "valkey_ca_certificates" {
  description = "The CA of Valkey's TLS certificate, for Kubernetes. On Cloud Run it's mounted already."
  value       = module.valkey.ca_certificates
}

output "database_ca_certificate" {
  description = "The CA of the database's TLS certificate, for Kubernetes. On Cloud Run the gateway reads it from a secret."
  # The provider marks the block as sensitive, and a CA certificate is public.
  value = nonsensitive(module.database.ca_certificate)
}

output "ci" {
  description = "Values for google-github-actions/auth."
  value       = one(module.ci[*].auth)
}
