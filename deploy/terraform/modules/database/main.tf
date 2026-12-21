# Postgres for usage, grants and the audit log. Only admin, worker and migrate
# get a login, through IAM, so there is no password.

resource "google_sql_database_instance" "this" {
  name                = var.name
  region              = var.region
  database_version    = var.settings.version
  deletion_protection = var.deletion_protection

  settings {
    tier                        = var.settings.tier
    edition                     = var.settings.edition
    availability_type           = "REGIONAL"
    disk_type                   = "PD_SSD"
    disk_size                   = var.settings.disk_gb
    disk_autoresize             = true
    deletion_protection_enabled = var.deletion_protection
    user_labels                 = var.labels

    ip_configuration {
      ipv4_enabled    = false
      private_network = var.network_id
      ssl_mode        = "ENCRYPTED_ONLY"
    }

    database_flags {
      name  = "cloudsql.iam_authentication"
      value = "on"
    }

    backup_configuration {
      enabled                        = true
      point_in_time_recovery_enabled = true
      start_time                     = "02:00"

      backup_retention_settings {
        retained_backups = var.settings.retained_backups
      }
    }

    maintenance_window {
      day          = 7
      hour         = 3
      update_track = "stable"
    }

    insights_config {
      query_insights_enabled = true
    }
  }

  lifecycle {
    precondition {
      condition     = var.peering != ""
      error_message = "The private services connection has to exist first."
    }

    # Cloud SQL grows the disk itself.
    ignore_changes = [settings[0].disk_size]
  }
}

resource "google_sql_database" "this" {
  name     = "aigw"
  instance = google_sql_database_instance.this.name
}

resource "google_sql_user" "this" {
  for_each = var.users

  instance = google_sql_database_instance.this.name
  type     = "CLOUD_IAM_SERVICE_ACCOUNT"

  # Cloud SQL wants the address without this suffix.
  name = trimsuffix(each.value, ".gserviceaccount.com")

  # An IAM user starts without any rights. The one that runs the migrations
  # creates the tables, and the role `store.postgres.owner` with the logins in
  # `store.postgres.members` if they are set. `all` is one service for
  # everything.
  database_roles = contains(["all", "migrate"], each.key) ? ["cloudsqlsuperuser"] : null
}
