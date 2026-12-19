# The shared state. The scripts touch a user's keys and the event stream
# together, so cluster mode has to be off.

resource "google_memorystore_instance" "this" {
  instance_id                 = var.name
  location                    = var.region
  engine_version              = var.settings.engine_version
  mode                        = "CLUSTER_DISABLED"
  shard_count                 = 1
  replica_count               = var.settings.replicas
  node_type                   = var.settings.node_type
  authorization_mode          = "IAM_AUTH"
  transit_encryption_mode     = "SERVER_AUTHENTICATION"
  deletion_protection_enabled = var.deletion_protection
  labels                      = var.labels

  # Never drop a key to make room. A full instance refuses writes instead, and
  # the alert on memory comes long before that.
  engine_configs = {
    "maxmemory-policy" = "noeviction"
  }

  # Append-only file, so a restart loses about a second of events at most.
  persistence_config {
    mode = "AOF"

    aof_config {
      append_fsync = "EVERY_SEC"
    }
  }

  zone_distribution_config {
    mode = "MULTI_ZONE"
  }

  desired_auto_created_endpoints {
    network    = var.network_id
    project_id = var.project_id
  }

  maintenance_policy {
    weekly_maintenance_window {
      day = "SUNDAY"

      start_time {
        hours = 3
      }
    }
  }

  lifecycle {
    precondition {
      condition     = var.connection_policy != ""
      error_message = "The service connection policy has to exist first."
    }

    precondition {
      condition     = var.settings.replicas >= 1
      error_message = "Without a replica, the loss of one node stops the gateway."
    }
  }
}
