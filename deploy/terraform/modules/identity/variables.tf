variable "project_id" {
  description = "Project of the service accounts."
  type        = string
}

variable "name" {
  description = "Prefix of the account names."
  type        = string
}

variable "database_roles" {
  description = "Roles that may sign in to Postgres."
  type        = set(string)

  validation {
    condition     = !contains(var.database_roles, "serve")
    error_message = "serve never gets access to Postgres."
  }
}

variable "valkey_roles" {
  description = "Roles that may sign in to Valkey."
  type        = set(string)
}

variable "kubernetes" {
  description = "Workload pool and namespace, when Kubernetes runs the containers."
  type = object({
    workload_pool = string
    namespace     = string
  })
}
