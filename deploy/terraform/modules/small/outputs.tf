output "backend_service_id" {
  description = "Give this to a host rule or a path rule of a load balancer."
  value       = google_compute_backend_service.this.id
}

output "config_values" {
  description = "What the config needs from here, in the shape of the config. None of it is secret."
  value = {
    state = {
      redis = {
        address  = module.valkey.address
        tls      = true
        ca       = "gcp-sm://${var.project_id}/${google_secret_manager_secret.certificate["valkey-ca"].secret_id}"
        password = "gcp-iam://"
      }
    }
    store = {
      postgres = {
        address  = module.database.address
        database = module.database.database
        username = local.database_user
        password = "gcp-iam://"
        tls      = "verify-ca"
        ca       = "gcp-sm://${var.project_id}/${google_secret_manager_secret.certificate["database-ca"].secret_id}"
      }
    }
    sealing = {
      active = "key-${var.sealing_generation}"
      keys = [{
        id     = "key-${var.sealing_generation}"
        secret = "gcp-sm://${var.project_id}/${google_secret_manager_secret.sealing.secret_id}"
      }]
    }
  }
}

output "scim_backend_service_id" {
  description = "Give this to a rule for `/scim/v2` and `/scim/v2/*`. Null without `scim.enabled`."
  value       = one(google_compute_backend_service.scim[*].id)
}
