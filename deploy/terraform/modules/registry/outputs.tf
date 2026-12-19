output "repository" {
  description = "Stands in for ghcr.io in an image name."
  value       = "${google_artifact_registry_repository.ghcr.location}-docker.pkg.dev/${google_artifact_registry_repository.ghcr.project}/${google_artifact_registry_repository.ghcr.repository_id}"
}
