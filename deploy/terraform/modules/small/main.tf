# The whole gateway as one Cloud Run service with its own network, Valkey and
# Cloud SQL: for a trial with real traffic or for a small team. It shares
# nothing with a gateway that is already in the project except the service
# account it runs as, which is what the providers trust.
#
# It ends in a backend service. A load balancer that is already there routes
# to it with one rule, or deploy/terraform/modules/loadbalancer makes a new one.
#
# There are no passwords: the service signs in to Valkey and to Postgres with
# the identity of its service account.

locals {
  # Cloud SQL wants the address without this suffix.
  database_user = trimsuffix(var.service_account, ".gserviceaccount.com")

  # Public certificates. They are in Secret Manager because the gateway reads
  # references, and Cloud Run has no other place for a file.
  certificates = {
    valkey-ca   = module.valkey.ca_certificates
    database-ca = module.database.ca_certificate
  }

  grants = [
    "roles/memorystore.dbConnectionUser",
    "roles/cloudsql.instanceUser",
  ]
}

module "network" {
  source = "../network"

  name        = var.name
  region      = var.region
  subnet_cidr = var.subnet_cidr
}

module "database" {
  source = "../database"

  name                = var.name
  region              = var.region
  labels              = var.labels
  settings            = var.database
  network_id          = module.network.network_id
  peering             = module.network.private_services_connection
  users               = { all = var.service_account }
  deletion_protection = var.deletion_protection
}

module "valkey" {
  source = "../valkey"

  project_id          = var.project_id
  name                = var.name
  region              = var.region
  labels              = var.labels
  settings            = var.valkey
  network_id          = module.network.network_id
  connection_policy   = module.network.valkey_connection_policy
  deletion_protection = var.deletion_protection
}

resource "google_project_iam_member" "this" {
  for_each = toset(local.grants)

  project = var.project_id
  role    = each.value
  member  = "serviceAccount:${var.service_account}"
}

# --- Secrets ------------------------------------------------------------------

resource "google_secret_manager_secret" "certificate" {
  for_each = local.certificates

  secret_id = "${var.name}-${each.key}"
  labels    = var.labels

  replication {
    user_managed {
      replicas {
        location = var.region
      }
    }
  }
}

resource "google_secret_manager_secret_version" "certificate" {
  for_each = local.certificates

  secret      = google_secret_manager_secret.certificate[each.key].id
  secret_data = each.value

  lifecycle {
    create_before_destroy = true
  }
}

# The key that seals encrypted reasoning. It is made here and never enters the
# state.
ephemeral "random_password" "sealing" {
  length  = 32
  special = true
}

resource "google_secret_manager_secret" "sealing" {
  secret_id = "${var.name}-sealing"
  labels    = var.labels

  replication {
    user_managed {
      replicas {
        location = var.region
      }
    }
  }
}

resource "google_secret_manager_secret_version" "sealing" {
  secret                 = google_secret_manager_secret.sealing.id
  secret_data_wo         = base64encode(ephemeral.random_password.sealing.result)
  secret_data_wo_version = var.sealing_generation
}

resource "google_secret_manager_secret_iam_member" "this" {
  for_each = merge(
    { for name, secret in google_secret_manager_secret.certificate : name => secret.id },
    { sealing = google_secret_manager_secret.sealing.id },
  )

  secret_id = each.value
  role      = "roles/secretmanager.secretAccessor"
  member    = "serviceAccount:${var.service_account}"
}

# --- The service --------------------------------------------------------------

# Made once there is a config. The first apply makes the data stores, whose
# addresses the config has to name.
resource "google_cloud_run_v2_service" "this" {
  count = var.config_object == null ? 0 : 1

  name     = var.name
  location = var.region
  labels   = var.labels

  ingress              = "INGRESS_TRAFFIC_INTERNAL_LOAD_BALANCER"
  default_uri_disabled = true
  invoker_iam_disabled = true # the gateway checks every token itself
  deletion_protection  = false

  scaling {
    scaling_mode          = "MANUAL"
    manual_instance_count = var.instances
  }

  template {
    service_account                  = var.service_account
    max_instance_request_concurrency = var.size.concurrency
    timeout                          = "3600s"

    vpc_access {
      egress = "PRIVATE_RANGES_ONLY"

      network_interfaces {
        network    = module.network.network_id
        subnetwork = module.network.subnet_id
      }
    }

    containers {
      name  = "aigw"
      image = var.image
      args  = ["all", "--migrate", "--config", var.config_object]

      # h2c, because Cloud Run caps HTTP/1 request bodies at 32 MiB.
      ports {
        name           = "h2c"
        container_port = 8080
      }

      resources {
        limits            = { cpu = var.size.cpu, memory = var.size.memory }
        cpu_idle          = false # the background jobs run between requests
        startup_cpu_boost = true
      }

      startup_probe {
        period_seconds    = 2
        timeout_seconds   = 1
        failure_threshold = 60

        http_get {
          path = "/readyz"
          port = 8080
        }
      }

      liveness_probe {
        period_seconds    = 10
        timeout_seconds   = 3
        failure_threshold = 6

        http_get {
          path = "/healthz"
          port = 8080
        }
      }
    }
  }

  depends_on = [
    google_project_iam_member.this,
    google_secret_manager_secret_iam_member.this,
    google_secret_manager_secret_version.certificate,
    google_secret_manager_secret_version.sealing,
  ]
}

# --- What a load balancer routes to -------------------------------------------

resource "google_compute_region_network_endpoint_group" "this" {
  name                  = var.name
  region                = var.region
  network_endpoint_type = "SERVERLESS"

  cloud_run {
    service = var.name
  }

  depends_on = [google_cloud_run_v2_service.this]
}

resource "google_compute_backend_service" "this" {
  name                  = var.name
  load_balancing_scheme = "EXTERNAL_MANAGED"
  security_policy       = var.security_policy

  backend {
    group = google_compute_region_network_endpoint_group.this.id
  }
}

# --- Provisioning ---------------------------------------------------------------

module "scim_policy" {
  source = "../scimpolicy"
  count  = var.scim.enabled ? 1 : 0

  name          = "${var.name}-scim"
  allowed_cidrs = var.scim.allowed_cidrs
}

resource "google_compute_backend_service" "scim" {
  count = var.scim.enabled ? 1 : 0

  name                  = "${var.name}-scim"
  load_balancing_scheme = "EXTERNAL_MANAGED"
  security_policy       = module.scim_policy[0].id

  backend {
    group = google_compute_region_network_endpoint_group.this.id
  }
}
