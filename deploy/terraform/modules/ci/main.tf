# Lets one environment of one GitHub repository deploy, without a key. Protect
# that environment with required reviewers: whoever can run a job in it can
# deploy.

resource "google_iam_workload_identity_pool" "github" {
  workload_identity_pool_id = "${var.name}-github"
  display_name              = "GitHub Actions"
}

resource "google_iam_workload_identity_pool_provider" "github" {
  workload_identity_pool_id          = google_iam_workload_identity_pool.github.workload_identity_pool_id
  workload_identity_pool_provider_id = "github"

  # A token without an environment fails the comparison and is refused.
  attribute_condition = "assertion.repository_id == '${var.github.repository_id}' && assertion.environment == '${var.github.environment}'"

  attribute_mapping = {
    "google.subject"          = "assertion.sub"
    "attribute.repository_id" = "assertion.repository_id"
  }

  oidc {
    issuer_uri = "https://token.actions.githubusercontent.com"
  }
}

resource "google_service_account" "deploy" {
  account_id   = "${var.name}-deploy"
  display_name = "aigw deploy"
  description  = "GitHub Actions: uploads config and policies, and rolls out versions"
}

resource "google_service_account_iam_member" "github" {
  service_account_id = google_service_account.deploy.name
  role               = "roles/iam.workloadIdentityUser"
  member             = "principalSet://iam.googleapis.com/${google_iam_workload_identity_pool.github.name}/attribute.repository_id/${var.github.repository_id}"
}

# Deploying a revision means running code as its service account.
resource "google_service_account_iam_member" "act_as" {
  for_each = var.cloudrun ? var.service_accounts : {}

  service_account_id = each.value
  role               = "roles/iam.serviceAccountUser"
  member             = google_service_account.deploy.member
}

# developer changes services and starts jobs, but can't change who may call them.
resource "google_project_iam_member" "run" {
  count = var.cloudrun ? 1 : 0

  project = var.project_id
  role    = "roles/run.developer"
  member  = google_service_account.deploy.member
}

# The canary reads the error rate of the new revision.
resource "google_project_iam_member" "metrics" {
  count = var.cloudrun ? 1 : 0

  project = var.project_id
  role    = "roles/monitoring.viewer"
  member  = google_service_account.deploy.member
}

# Replacing an object needs the right to delete it. The buckets keep versions,
# so the old one stays.
resource "google_storage_bucket_iam_member" "upload" {
  for_each = { config = var.config_bucket, policies = var.policies_bucket, limits = var.limits_bucket }

  bucket = each.value
  role   = "roles/storage.objectUser"
  member = google_service_account.deploy.member
}
