# Plans everything against a fake provider: no account, no credentials.
#   tofu init -backend=false && tofu test

mock_provider "google" {
  mock_resource "google_service_account" {
    defaults = {
      name      = "projects/example-project/serviceAccounts/aigw-test@example-project.iam.gserviceaccount.com"
      email     = "aigw-test@example-project.iam.gserviceaccount.com"
      member    = "serviceAccount:aigw-test@example-project.iam.gserviceaccount.com"
      unique_id = "100000000000000000001"
    }
  }

  mock_resource "google_compute_network" {
    defaults = { id = "projects/example-project/global/networks/aigw" }
  }

  mock_resource "google_sql_database_instance" {
    defaults = {
      server_ca_cert = [{ cert = "-----BEGIN CERTIFICATE-----", common_name = "", create_time = "", expiration_time = "", sha1_fingerprint = "" }]
    }
  }

  mock_resource "google_memorystore_instance" {
    defaults = {
      endpoints = [{
        connections = [
          { psc_auto_connection = [{ connection_type = "CONNECTION_TYPE_READER", forwarding_rule = "", ip_address = "10.20.0.6", network = "", port = 6379, project_id = "", psc_connection_id = "", service_attachment = "" }] },
          { psc_auto_connection = [{ connection_type = "CONNECTION_TYPE_PRIMARY", forwarding_rule = "", ip_address = "10.20.0.5", network = "", port = 6379, project_id = "", psc_connection_id = "", service_attachment = "" }] },
        ]
      }]
      managed_server_ca = [{ ca_certs = [{ certificates = ["-----BEGIN CERTIFICATE-----"] }] }]
    }
  }
}

variables {
  project_id    = "example-project"
  region        = "europe-west4"
  image         = "ghcr.io/spechtlabs/ai-gateway@sha256:0000000000000000000000000000000000000000000000000000000000000000"
  config_object = "gs://example-config/config.yaml#1765990000"
  domains       = { api = "ai.example.com", admin = "ai-admin.example.com" }
}

run "cloud_run" {
  command = plan

  variables {
    admin_allowed_cidrs = ["192.0.2.0/24", "198.51.100.0/24"]
    api_allowed_cidrs   = ["192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/26", "203.0.113.64/26", "203.0.113.128/26", "203.0.113.192/26"]
    github              = { repository_id = "123456", environment = "production" }
  }

  assert {
    condition     = output.config_values["state.redis.address"] == "10.20.0.5:6379"
    error_message = "The config has to name the primary, not the address for reading."
  }

  assert {
    condition     = output.config_values["state.redis.ca"] == "file:///etc/aigw/ca/valkey.pem" && output.config_values["store.postgres.tls"] == "verify-ca"
    error_message = "The config has to check Valkey and Postgres against their own CAs."
  }

  assert {
    condition     = alltrue([for service in module.cloudrun[0].environment_names : !contains(service, "SSL_CERT_DIR")])
    error_message = "No role may trust the CA of Valkey for every connection."
  }

  assert {
    condition     = !contains(keys(output.config_values["store.postgres.username"]), "serve")
    error_message = "serve must not have a login in Postgres."
  }
}

run "one_address" {
  command = plan

  variables {
    domains = { api = "ai.example.com" }
  }

  assert {
    condition     = length(output.dns_authorizations) == 1
    error_message = "Without a host name for admin there is one certificate."
  }
}

run "kubernetes" {
  command = plan

  variables {
    platform      = "none"
    image         = null
    config_object = null
    kubernetes    = { workload_pool = "example-project.svc.id.goog", namespace = "aigw" }
  }

  assert {
    condition     = output.load_balancer_ip == null
    error_message = "Without Cloud Run there is no load balancer here."
  }
}

run "image_needs_a_digest" {
  command = plan

  variables {
    image = "ghcr.io/spechtlabs/ai-gateway:latest"
  }

  expect_failures = [var.image]
}

run "config_needs_a_generation" {
  command = plan

  variables {
    config_object = "gs://example-config/config.yaml"
  }

  expect_failures = [var.config_object]
}

run "scim" {
  command = plan

  variables {
    api_allowed_cidrs = ["192.0.2.0/24"]
    scim              = { enabled = true }
  }

  assert {
    condition     = length(module.loadbalancer[0].scim_rules) == 2
    error_message = "Both host names send /scim/v2 to the backend with its own policy."
  }
}

run "stored_content_needs_the_key_at_admin" {
  command = plan

  variables {
    stored_content = true
  }

  expect_failures = [var.stored_content]
}

run "stored_content" {
  command = plan

  variables {
    stored_content = true
    secrets        = { "sealing-key-1" = ["serve", "admin"] }
  }

  assert {
    condition     = length(module.storage.sealing_members) == 2
    error_message = "Serve seals and admin opens."
  }
}
