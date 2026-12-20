variable "project_id" {
  description = "Project to deploy into. It may hold another gateway already."
  type        = string
}

variable "region" {
  description = "Region of everything here."
  type        = string
}

variable "name" {
  description = "Name of the service and prefix of everything else. Pick one that nothing in the project has."
  type        = string
  default     = "aigw"
}

variable "labels" {
  description = "Labels for every resource that takes them."
  type        = map(string)
  default     = {}
}

variable "image" {
  description = "Image of the gateway with its digest, in a registry the service account can pull from."
  type        = string

  validation {
    condition     = can(regex("@sha256:[0-9a-f]{64}$", var.image))
    error_message = "Give the image with its digest (`...@sha256:...`), so that a tag can't change what runs."
  }
}

variable "config_object" {
  description = "The config, as gs://bucket/object#generation, in a bucket the service account can read. Leave it out for the first apply: the config needs the addresses in the output `config_values`, so the service is only made once this is set."
  type        = string
  default     = null

  validation {
    condition     = var.config_object == null || can(regex("^gs://[^/]+/.+#[0-9]+$", var.config_object))
    error_message = "Give the config with its generation (`gs://bucket/object#1234`), so that an upload can't change what runs."
  }
}

variable "service_account" {
  description = "Email of an existing service account to run as. To take over the provider sign-in of a gateway that is already there, give the account it runs as: the roles at AWS and Azure trust exactly that account, and nothing changes there."
  type        = string

  validation {
    condition     = endswith(var.service_account, ".gserviceaccount.com")
    error_message = "Give the email address of a service account."
  }
}

variable "subnet_cidr" {
  description = "Range of the service's own subnet. It must not overlap with a network this one will be peered with."
  type        = string
  default     = "10.90.0.0/24"
}

variable "database" {
  description = "Size of the Cloud SQL instance."
  type = object({
    version          = optional(string, "POSTGRES_18")
    edition          = optional(string, "ENTERPRISE")
    tier             = optional(string, "db-custom-1-3840")
    disk_gb          = optional(number, 20)
    retained_backups = optional(number, 7)
  })
  default = {}
}

variable "valkey" {
  description = "Size of the Valkey instance. SHARED_CORE_NANO has 1.4 GB, which holds the usage events of about three hours at 100 requests per second while Postgres is away."
  type = object({
    engine_version = optional(string, "VALKEY_8_0")
    node_type      = optional(string, "SHARED_CORE_NANO")
    replicas       = optional(number, 1)
  })
  default = {}
}

variable "instances" {
  description = "Instances of the one service. It scales by hand, because every instance also runs the background jobs."
  type        = number
  default     = 1
}

variable "size" {
  description = "Size of an instance."
  type        = object({ cpu = string, memory = string, concurrency = number })
  default     = { cpu = "2", memory = "2Gi", concurrency = 200 }
}

variable "security_policy" {
  description = "ID of a Cloud Armor policy for the backend service, for example the one of a load balancer that is already there. Null for none."
  type        = string
  default     = null
}

variable "sealing_generation" {
  description = "Raise it for a new sealing key. Conversations sealed with the old one then lose their encrypted reasoning, so do it between trials, not during one."
  type        = number
  default     = 1
}

variable "deletion_protection" {
  description = "Refuse to delete the database and Valkey."
  type        = bool
  default     = true
}

variable "scim" {
  description = "Make a second backend service for `/scim/v2/`, with a policy of its own, for the identity provider that provisions users and groups. It calls from its own networks, so it can't pass the policy of the rest."
  type = object({
    enabled       = optional(bool, false)
    allowed_cidrs = optional(list(string), [])
  })
  default = {}
}
