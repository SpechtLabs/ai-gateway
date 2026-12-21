# Secrets, the key that protects the sealing keys, and the buckets for config,
# policies and user limits.

# --- Secrets ------------------------------------------------------------------

# Terraform creates the secret, a person adds the value. So no value is ever in
# the state or in a plan.
resource "google_secret_manager_secret" "this" {
  for_each = var.secrets

  secret_id           = "${var.name}-${each.key}"
  labels              = var.labels
  deletion_protection = var.deletion_protection

  replication {
    user_managed {
      replicas {
        location = var.region
      }
    }
  }
}

resource "google_secret_manager_secret_iam_member" "this" {
  for_each = merge([
    for secret, roles in var.secrets : { for role in roles : "${secret} ${role}" => { secret = secret, role = role } }
  ]...)

  secret_id = google_secret_manager_secret.this[each.value.secret].id
  role      = "roles/secretmanager.secretAccessor"
  member    = "serviceAccount:${var.service_accounts[each.value.role]}"
}

# --- KMS ----------------------------------------------------------------------

resource "google_kms_key_ring" "this" {
  name     = var.name
  location = var.region
}

# Encrypts the sealing keys, which are stored in Secret Manager. Losing this key
# loses every compacted conversation, so it can't be destroyed from here.
resource "google_kms_crypto_key" "sealing" {
  name                       = "sealing"
  key_ring                   = google_kms_key_ring.this.id
  purpose                    = "ENCRYPT_DECRYPT"
  rotation_period            = "7776000s" # 90 days. Old versions stay readable
  destroy_scheduled_duration = "7776000s"
  labels                     = var.labels

  version_template {
    algorithm        = "GOOGLE_SYMMETRIC_ENCRYPTION"
    protection_level = "HSM"
  }

  lifecycle {
    prevent_destroy = true
  }
}

# `serve` seals. `admin` joins only where the gateway keeps prompts and answers,
# because it opens them for a reader.
resource "google_kms_crypto_key_iam_member" "this" {
  for_each = toset(var.sealing_roles)

  crypto_key_id = google_kms_crypto_key.sealing.id
  role          = "roles/cloudkms.cryptoKeyDecrypter"
  member        = "serviceAccount:${var.service_accounts[each.key]}"
}

moved {
  from = google_kms_crypto_key_iam_member.serve
  to   = google_kms_crypto_key_iam_member.this["serve"]
}

# --- Buckets ------------------------------------------------------------------

locals {
  # A revision is tied to the generation of its config object, so old
  # generations must outlive the revisions.
  buckets = {
    config   = { readers = ["serve", "admin", "worker", "migrate"], keep = 100 }
    policies = { readers = ["serve", "admin", "worker"], keep = 50 }
    limits   = { readers = ["serve", "admin", "worker"], keep = 50 }
  }
}

resource "google_storage_bucket" "this" {
  for_each = local.buckets

  name                        = "${var.project_id}-${var.name}-${each.key}"
  location                    = var.region
  uniform_bucket_level_access = true
  public_access_prevention    = "enforced"
  labels                      = var.labels

  versioning {
    enabled = true
  }

  # Deletes a replaced version only when it is old and many newer ones exist.
  lifecycle_rule {
    condition {
      num_newer_versions         = each.value.keep
      days_since_noncurrent_time = 180
    }

    action {
      type = "Delete"
    }
  }
}

resource "google_storage_bucket_iam_member" "readers" {
  for_each = merge([
    for bucket, settings in local.buckets : { for role in settings.readers : "${bucket} ${role}" => { bucket = bucket, role = role } }
  ]...)

  bucket = google_storage_bucket.this[each.value.bucket].name
  role   = "roles/storage.objectViewer"
  member = "serviceAccount:${var.service_accounts[each.value.role]}"
}
