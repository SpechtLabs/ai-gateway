output "auth" {
  description = "Inputs of google-github-actions/auth."
  value = {
    workload_identity_provider = google_iam_workload_identity_pool_provider.github.name
    service_account            = google_service_account.deploy.email
  }
}
