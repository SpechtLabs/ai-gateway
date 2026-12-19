terraform {
  required_version = ">= 1.11"

  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "~> 8.12"
    }
  }

  # The state holds no secret values, but it names every resource. Keep it in a
  # versioned bucket, and pass the name at init:
  #   tofu init -backend-config=bucket=<bucket> -backend-config=prefix=aigw
  backend "gcs" {}
}

provider "google" {
  project = var.project_id
  region  = var.region
}
