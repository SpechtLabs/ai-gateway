variable "project_id" {
  description = "Project that is deployed to."
  type        = string
}

variable "name" {
  description = "Prefix of the resource names."
  type        = string
}

variable "github" {
  description = "Repository, by numeric ID, and environment that may deploy."
  type = object({
    repository_id = string
    environment   = string
  })

  validation {
    condition     = can(regex("^[0-9]+$", var.github.repository_id)) && can(regex("^[A-Za-z0-9_-]+$", var.github.environment))
    error_message = "repository_id is a number, and environment has only letters, digits, - and _."
  }
}

variable "service_accounts" {
  description = "Resource names of the accounts the containers run as, by role."
  type        = map(string)
}

variable "config_bucket" {
  description = "Bucket of the config."
  type        = string
}

variable "policies_bucket" {
  description = "Bucket of the policies."
  type        = string
}

variable "limits_bucket" {
  description = "Bucket of the user limits."
  type        = string
}

variable "cloudrun" {
  description = "Also allow deployments to Cloud Run."
  type        = bool
}
