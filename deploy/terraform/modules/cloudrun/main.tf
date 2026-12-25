# The four roles on Cloud Run. Terraform creates them and owns their size,
# network and identity. deploy/cloudrun/rollout.sh owns what runs: the image,
# the config generation and the split of traffic. Those are ignored here, so an
# apply can't undo a rollout or skip its checks.

locals {
  collector_image = "us-docker.pkg.dev/cloud-ops-agents-artifacts/google-cloud-opentelemetry-collector/otelcol-google:0.167.0"

  ports = { serve = 8080, worker = 8081, admin = 8082 }

  # Where the CA of Valkey is mounted. The config names the file in
  # `state.redis.ca`, so that it is trusted for Valkey and for nothing else.
  # It used to be in SSL_CERT_DIR, which made every connection of the process
  # trust it, the ones to the providers included.
  ca_directory = "/etc/aigw/ca"
  valkey_ca    = "file://${local.ca_directory}/valkey.pem"

  environment = {
    OTEL_EXPORTER_OTLP_ENDPOINT = "localhost:4317"
    OTEL_EXPORTER_OTLP_INSECURE = "true"
  }

  # Each role has its own Postgres login, so the shared config says
  # `username: "${AIGW_POSTGRES_USER:-}"`. serve gets none.
  environments = {
    for role, email in var.service_accounts : role => merge(
      local.environment,
      role == "serve" ? {} : { AIGW_POSTGRES_USER = trimsuffix(email, ".gserviceaccount.com") },
    )
  }

  services = {
    serve = {
      cpu = var.serve.cpu, memory = var.serve.memory, concurrency = var.serve.concurrency, timeout = "3600s"
      min = var.serve.min_instances, max = var.serve.max_instances, utilization = var.serve.concurrency_utilization
    }
    admin = { cpu = "1", memory = "1Gi", concurrency = 80, timeout = "300s", min = 2, max = 4, utilization = null }
  }
}

# The CA is public. It's in Secret Manager because Cloud Run mounts files from
# there.
resource "google_secret_manager_secret" "valkey_ca" {
  secret_id = "${var.name}-valkey-ca"
  labels    = var.labels

  replication {
    user_managed {
      replicas {
        location = var.region
      }
    }
  }
}

resource "google_secret_manager_secret_version" "valkey_ca" {
  secret      = google_secret_manager_secret.valkey_ca.id
  secret_data = var.valkey_ca

  lifecycle {
    create_before_destroy = true
  }
}

resource "google_secret_manager_secret_iam_member" "valkey_ca" {
  for_each = toset(["serve", "admin", "worker"])

  secret_id = google_secret_manager_secret.valkey_ca.id
  role      = "roles/secretmanager.secretAccessor"
  member    = "serviceAccount:${var.service_accounts[each.key]}"
}

# The CA of the database's certificate, which is public too. The gateway
# reads it through `store.postgres.ca`, as a reference, so nothing mounts it.
resource "google_secret_manager_secret" "database_ca" {
  secret_id = "${var.name}-database-ca"
  labels    = var.labels

  replication {
    user_managed {
      replicas {
        location = var.region
      }
    }
  }
}

resource "google_secret_manager_secret_version" "database_ca" {
  secret      = google_secret_manager_secret.database_ca.id
  secret_data = var.database_ca

  lifecycle {
    create_before_destroy = true
  }
}

resource "google_secret_manager_secret_iam_member" "database_ca" {
  for_each = toset(["admin", "worker", "migrate"])

  secret_id = google_secret_manager_secret.database_ca.id
  role      = "roles/secretmanager.secretAccessor"
  member    = "serviceAccount:${var.service_accounts[each.key]}"
}

resource "google_cloud_run_v2_service" "this" {
  for_each = local.services

  name                = "${var.name}-${each.key}"
  location            = var.region
  labels              = var.labels
  deletion_protection = var.deletion_protection

  # Only the load balancer and the VPC get in, so nobody skips Cloud Armor.
  ingress = "INGRESS_TRAFFIC_INTERNAL_LOAD_BALANCER"

  # Cloud Run would read the Authorization header as a Google token. It carries
  # the user's token, which the gateway checks itself.
  invoker_iam_disabled = true

  template {
    service_account                  = var.service_accounts[each.key]
    timeout                          = each.value.timeout
    max_instance_request_concurrency = each.value.concurrency
    execution_environment            = "EXECUTION_ENVIRONMENT_GEN2"

    scaling {
      min_instance_count      = each.value.min
      max_instance_count      = each.value.max
      concurrency_utilization = each.value.utilization
    }

    vpc_access {
      egress = "PRIVATE_RANGES_ONLY"

      network_interfaces {
        network    = var.network_id
        subnetwork = var.subnet_id
      }
    }

    containers {
      name       = "aigw"
      image      = var.image
      args       = [each.key, "--config", var.config_object]
      depends_on = ["collector"]

      # h2c, because Cloud Run caps HTTP/1 request bodies at 32 MiB.
      ports {
        name           = "h2c"
        container_port = local.ports[each.key]
      }

      resources {
        limits            = { cpu = each.value.cpu, memory = each.value.memory }
        cpu_idle          = false # background refreshes run between requests
        startup_cpu_boost = true
      }

      dynamic "env" {
        for_each = local.environments[each.key]

        content {
          name  = env.key
          value = env.value
        }
      }

      volume_mounts {
        name       = "valkey-ca"
        mount_path = local.ca_directory
      }

      startup_probe {
        period_seconds    = 1
        timeout_seconds   = 1
        failure_threshold = 60

        http_get {
          path = "/readyz"
          port = local.ports[each.key]
        }
      }

      liveness_probe {
        period_seconds    = 10
        timeout_seconds   = 3
        failure_threshold = 6

        http_get {
          path = "/healthz"
          port = local.ports[each.key]
        }
      }
    }

    containers {
      name  = "collector"
      image = local.collector_image
      args  = ["--config=env:COLLECTOR_CONFIG"]

      env {
        name  = "COLLECTOR_CONFIG"
        value = templatefile("${path.module}/collector.yaml.tftpl", { role = each.key, port = local.ports[each.key], project_id = var.project_id })
      }

      resources {
        limits   = { cpu = "1", memory = "512Mi" }
        cpu_idle = false
      }

      startup_probe {
        period_seconds    = 2
        failure_threshold = 30

        http_get {
          path = "/"
          port = 13133
        }
      }
    }

    volumes {
      name = "valkey-ca"

      secret {
        secret = google_secret_manager_secret.valkey_ca.secret_id

        items {
          path    = "valkey.pem"
          version = google_secret_manager_secret_version.valkey_ca.version
        }
      }
    }
  }

  lifecycle {
    precondition {
      condition     = var.image != null && var.config_object != null
      error_message = "Cloud Run needs `image` and `config_object` for its first revision."
    }

    ignore_changes = [
      client,
      client_version,
      traffic,
      template[0].revision,
      template[0].containers[0].image,
      template[0].containers[0].args,
    ]
  }

  depends_on = [google_secret_manager_secret_iam_member.valkey_ca]
}

resource "google_cloud_run_v2_worker_pool" "worker" {
  name                = "${var.name}-worker"
  location            = var.region
  labels              = var.labels
  deletion_protection = var.deletion_protection

  scaling {
    manual_instance_count = var.worker_instances
  }

  template {
    service_account = var.service_accounts["worker"]

    vpc_access {
      egress = "PRIVATE_RANGES_ONLY"

      network_interfaces {
        network    = var.network_id
        subnetwork = var.subnet_id
      }
    }

    containers {
      name       = "aigw"
      image      = var.image
      args       = ["worker", "--config", var.config_object]
      depends_on = ["collector"]

      resources {
        limits = { cpu = "1", memory = "1Gi" }
      }

      dynamic "env" {
        for_each = local.environments["worker"]

        content {
          name  = env.key
          value = env.value
        }
      }

      volume_mounts {
        name       = "valkey-ca"
        mount_path = local.ca_directory
      }

      startup_probe {
        period_seconds    = 2
        failure_threshold = 30

        http_get {
          path = "/readyz"
          port = local.ports.worker
        }
      }

      liveness_probe {
        period_seconds    = 10
        timeout_seconds   = 3
        failure_threshold = 6

        http_get {
          path = "/healthz"
          port = local.ports.worker
        }
      }
    }

    containers {
      name  = "collector"
      image = local.collector_image
      args  = ["--config=env:COLLECTOR_CONFIG"]

      env {
        name  = "COLLECTOR_CONFIG"
        value = templatefile("${path.module}/collector.yaml.tftpl", { role = "worker", port = local.ports.worker, project_id = var.project_id })
      }

      resources {
        limits = { cpu = "1", memory = "512Mi" }
      }

      startup_probe {
        period_seconds    = 2
        failure_threshold = 30

        http_get {
          path = "/"
          port = 13133
        }
      }
    }

    volumes {
      name = "valkey-ca"

      secret {
        secret = google_secret_manager_secret.valkey_ca.secret_id

        items {
          path    = "valkey.pem"
          version = google_secret_manager_secret_version.valkey_ca.version
        }
      }
    }
  }

  lifecycle {
    ignore_changes = [
      client,
      client_version,
      template[0].client,
      template[0].client_version,
      template[0].revision,
      template[0].containers[0].image,
      template[0].containers[0].args,
    ]
  }

  depends_on = [google_secret_manager_secret_iam_member.valkey_ca]
}

resource "google_cloud_run_v2_job" "migrate" {
  name                = "${var.name}-migrate"
  location            = var.region
  labels              = var.labels
  deletion_protection = false

  template {
    template {
      service_account = var.service_accounts["migrate"]
      # Running it again is safe, and goes on where it stopped. A person
      # should still look at why it failed first.
      max_retries = 0
      # Building an index on hundreds of gigabytes takes hours.
      timeout = var.migrate_timeout

      vpc_access {
        egress = "PRIVATE_RANGES_ONLY"

        network_interfaces {
          network    = var.network_id
          subnetwork = var.subnet_id
        }
      }

      containers {
        name  = "aigw"
        image = var.image
        args  = ["migrate", "--config", var.config_object]

        resources {
          limits = { cpu = "1", memory = "512Mi" }
        }

        env {
          name  = "AIGW_POSTGRES_USER"
          value = local.environments["migrate"]["AIGW_POSTGRES_USER"]
        }
      }
    }
  }

  lifecycle {
    ignore_changes = [
      client,
      client_version,
      template[0].template[0].containers[0].image,
      template[0].template[0].containers[0].args,
    ]
  }
}
