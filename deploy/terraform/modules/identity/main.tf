# One service account per role, with only what that role needs. No keys: the
# platform hands out tokens, and AWS, Azure and Anthropic trust the numeric ID.

locals {
  roles = {
    serve   = "Inference. No access to Postgres"
    admin   = "Web UI, usage API, blocking users, grants"
    worker  = "Writes usage, refreshes prices and proofs"
    migrate = "Schema changes before a rollout"
  }

  telemetry_roles = [
    "roles/logging.logWriter",
    "roles/telemetry.metricsWriter",
    "roles/telemetry.tracesWriter",
  ]

  # Project-wide roles, because the project holds one Valkey and one Postgres.
  # Within Postgres, a role without a login can't sign in either way.
  grants = merge(
    { for pair in setproduct(keys(local.roles), local.telemetry_roles) : "${pair[0]} ${pair[1]}" => { role = pair[0], grant = pair[1] } },
    { for role in var.valkey_roles : "${role} valkey" => { role = role, grant = "roles/memorystore.dbConnectionUser" } },
    { for role in var.database_roles : "${role} login" => { role = role, grant = "roles/cloudsql.instanceUser" } },
  )
}

resource "google_service_account" "this" {
  for_each = local.roles

  account_id   = "${var.name}-${each.key}"
  display_name = "aigw ${each.key}"
  description  = each.value
}

resource "google_project_iam_member" "this" {
  for_each = local.grants

  project = var.project_id
  role    = each.value.grant
  member  = google_service_account.this[each.value.role].member
}

resource "google_service_account_iam_member" "kubernetes" {
  for_each = var.kubernetes == null ? {} : local.roles

  service_account_id = google_service_account.this[each.key].name
  role               = "roles/iam.workloadIdentityUser"
  member             = "serviceAccount:${var.kubernetes.workload_pool}[${var.kubernetes.namespace}/aigw-${each.key}]"
}
