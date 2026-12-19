terraform {
  required_version = ">= 1.11"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.75"
    }
  }
}

# Credentials for the account that runs the models. Apply this once per account:
# one for ordinary models, and one with retention mode `none` for models that
# need zero data retention.
provider "aws" {
  region              = var.region
  allowed_account_ids = [var.account_id]
}
