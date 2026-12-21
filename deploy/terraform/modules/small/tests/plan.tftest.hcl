# Plans without an account: the providers are mocked.

mock_provider "google" {
  mock_resource "google_compute_network" {
    defaults = { id = "projects/example/global/networks/aigw" }
  }

  mock_resource "google_memorystore_instance" {
    defaults = {
      endpoints = [{
        connections = [
          { psc_auto_connection = [{ connection_type = "CONNECTION_TYPE_PRIMARY", forwarding_rule = "", ip_address = "10.90.0.5", network = "", port = 6379, project_id = "", psc_connection_id = "", service_attachment = "" }] },
        ]
      }]
      managed_server_ca = [{ ca_certs = [{ certificates = ["-----BEGIN CERTIFICATE-----"] }] }]
    }
  }

  mock_resource "google_sql_database_instance" {
    defaults = {
      private_ip_address = "10.91.0.3"
      server_ca_cert     = [{ cert = "-----BEGIN CERTIFICATE-----", common_name = "", create_time = "", expiration_time = "", sha1_fingerprint = "" }]
    }
  }
}
mock_provider "random" {}

variables {
  project_id      = "example"
  region          = "europe-west3"
  image           = "europe-west3-docker.pkg.dev/example/images/aigw@sha256:0000000000000000000000000000000000000000000000000000000000000000"
  config_object   = "gs://example-config/aigw.yaml#1"
  service_account = "gateway@example.iam.gserviceaccount.com"
}

run "one_service" {
  command = plan

  assert {
    condition     = google_cloud_run_v2_service.this[0].template[0].containers[0].args == tolist(["all", "--migrate", "--config", "gs://example-config/aigw.yaml#1"])
    error_message = "The one service runs every role and applies the migrations."
  }

  assert {
    condition     = google_cloud_run_v2_service.this[0].template[0].service_account == "gateway@example.iam.gserviceaccount.com"
    error_message = "The service runs as the account the providers already trust."
  }

  assert {
    condition     = google_cloud_run_v2_service.this[0].ingress == "INGRESS_TRAFFIC_INTERNAL_LOAD_BALANCER"
    error_message = "Nothing reaches the service except through a load balancer."
  }

  assert {
    condition     = output.config_values.state.redis.password == "gcp-iam://" && output.config_values.store.postgres.password == "gcp-iam://"
    error_message = "Valkey and Postgres take the identity of the service account, not a password."
  }

  assert {
    condition     = output.config_values.store.postgres.username == "gateway@example.iam"
    error_message = "Cloud SQL wants the service account without its suffix."
  }

  assert {
    condition     = module.database.migrating_logins == ["gateway@example.iam"]
    error_message = "An IAM user has no rights of its own, so without a role the first start could not create the tables."
  }
}

run "image_needs_a_digest" {
  command = plan

  variables {
    image = "europe-west3-docker.pkg.dev/example/images/aigw:latest"
  }

  expect_failures = [var.image]
}

run "config_needs_a_generation" {
  command = plan

  variables {
    config_object = "gs://example-config/aigw.yaml"
  }

  expect_failures = [var.config_object]
}

run "a_person_is_no_service_account" {
  command = plan

  variables {
    service_account = "someone@example.com"
  }

  expect_failures = [var.service_account]
}

run "scim_has_its_own_policy" {
  command = plan

  variables {
    scim = { enabled = true, allowed_cidrs = ["198.51.100.0/24"] }
  }

  assert {
    condition     = length(google_compute_backend_service.scim) == 1
    error_message = "Provisioning gets a backend service of its own."
  }
}

run "data_stores_first" {
  command = plan

  variables {
    config_object = null
  }

  assert {
    condition     = length(google_cloud_run_v2_service.this) == 0
    error_message = "Without a config there is no service yet."
  }

  assert {
    condition     = output.config_values.state.redis.tls == true
    error_message = "The first apply already says what the config has to name."
  }
}
