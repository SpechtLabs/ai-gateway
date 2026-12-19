# Caches the public image from ghcr.io, so that a new instance doesn't depend
# on GitHub.

resource "google_artifact_registry_repository" "ghcr" {
  repository_id = "${var.name}-ghcr"
  location      = var.region
  format        = "DOCKER"
  mode          = "REMOTE_REPOSITORY"
  labels        = var.labels

  remote_repository_config {
    docker_repository {
      custom_repository {
        uri = "https://ghcr.io"
      }
    }
  }
}
