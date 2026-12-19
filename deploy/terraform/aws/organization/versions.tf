terraform {
  required_version = ">= 1.11"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.75"
    }
  }
}

# Credentials for the organization's management account, or for the account it
# delegated policies to. Not the ones of the role above.
provider "aws" {
  region = var.region
}
