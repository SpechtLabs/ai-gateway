# --- Where -------------------------------------------------------------------

variable "project_id" {
  description = "Google Cloud project that holds everything."
  type        = string
}

variable "region" {
  description = "Region of all regional resources. Decides where usage data is stored, not where models run."
  type        = string
}

variable "name" {
  description = "Prefix of all resource names."
  type        = string
  default     = "aigw"

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{1,14}$", var.name))
    error_message = "Use 2 to 15 lowercase letters, digits and hyphens, because service account names are short."
  }
}

variable "labels" {
  description = "Labels on every resource that takes them."
  type        = map(string)
  default     = {}
}

variable "deletion_protection" {
  description = "Refuse to delete the database, Valkey and the Cloud Run services. Turn it off only for throwaway environments."
  type        = bool
  default     = true
}

# --- What runs ---------------------------------------------------------------

variable "platform" {
  description = "Where the containers run: `cloudrun`, or `none` when Kubernetes runs them (decision D26). Network, data and identity are the same for both."
  type        = string
  default     = "cloudrun"

  validation {
    condition     = contains(["cloudrun", "none"], var.platform)
    error_message = "Use cloudrun or none."
  }
}

variable "image" {
  description = "Image of the first deployment, with its digest. Later versions come from deploy/cloudrun/rollout.sh, so changes here are ignored."
  type        = string
  default     = null

  validation {
    condition     = var.image == null ? true : can(regex("@sha256:[0-9a-f]{64}$", var.image))
    error_message = "Name the image by digest. A tag can change under a running service."
  }
}

variable "config_object" {
  description = "Config of the first deployment, as gs://bucket/object#generation. Later versions come from deploy/cloudrun/rollout.sh."
  type        = string
  default     = null

  validation {
    condition     = var.config_object == null ? true : can(regex("^gs://[^/]+/.+#[0-9]+$", var.config_object))
    error_message = "Use gs://bucket/object#generation, so that a rollback also restores the config."
  }
}

variable "serve" {
  description = "Size and scaling of the inference role."
  type = object({
    cpu           = optional(string, "2")
    memory        = optional(string, "4Gi")
    concurrency   = optional(number, 300)
    min_instances = optional(number, 3)
    max_instances = optional(number, 40)
    # Share of `concurrency` at which Cloud Run adds instances. Null keeps
    # Google's default. The plan's "scale at 300, refuse at 600" is
    # concurrency = 600 with concurrency_utilization = 0.5.
    concurrency_utilization = optional(number)
  })
  default = {}
}

variable "worker_instances" {
  description = "Number of workers. All of them are active, and two survive the loss of one."
  type        = number
  default     = 2
}

variable "kubernetes" {
  description = "Set this when Kubernetes runs the containers: lets the Kubernetes service accounts aigw-serve, aigw-admin, aigw-worker and aigw-migrate in this namespace act as the Google ones."
  type = object({
    workload_pool = string # PROJECT_ID.svc.id.goog
    namespace     = string
  })
  default = null
}

# --- Data --------------------------------------------------------------------

variable "database" {
  description = "Cloud SQL for PostgreSQL."
  type = object({
    version          = optional(string, "POSTGRES_18")
    edition          = optional(string, "ENTERPRISE")
    tier             = optional(string, "db-custom-2-8192")
    disk_gb          = optional(number, 100)
    retained_backups = optional(number, 14)
  })
  default = {}
}

variable "valkey" {
  description = "Memorystore for Valkey. The node has to hold the usage events of 24 hours, in case Postgres is down that long. An event takes about 1 KB, so that is 9 GB at 100 requests per second, and everything else stays below 100 MB at that load. docs/guides/operate.md has a table for other loads."
  type = object({
    engine_version = optional(string, "VALKEY_8_0")
    # HIGHMEM_MEDIUM has 13 GB, of which 10.4 GB take keys by default. That
    # holds 24 hours of events up to about 115 requests per second around the
    # clock, and 27 hours at 100. STANDARD_LARGE takes 20.8 GB and
    # HIGHMEM_XLARGE 46.4 GB. The sizes are from
    # https://docs.cloud.google.com/memorystore/docs/valkey/instance-node-specification
    node_type = optional(string, "HIGHMEM_MEDIUM")
    replicas  = optional(number, 1)
  })
  default = {}
}

variable "secrets" {
  description = "Secrets to create, without values, and the roles (serve, admin, worker, migrate) that may read each. Sealing keys belong here too, encrypted with the KMS key."
  type        = map(set(string))
  default = {
    "sealing-key-1"  = ["serve"]
    "vercel-api-key" = ["serve", "worker"]
  }

  validation {
    condition     = alltrue([for roles in values(var.secrets) : length(setsubtract(roles, ["serve", "admin", "worker", "migrate"])) == 0])
    error_message = "The roles are serve, admin, worker and migrate."
  }
}

variable "use_registry_mirror" {
  description = "Create an Artifact Registry repository that caches ghcr.io. Instances then start without GitHub."
  type        = bool
  default     = true
}

# --- Network -----------------------------------------------------------------

variable "subnet_cidr" {
  description = "Addresses for the containers. Cloud Run needs a /26 or larger and uses several per instance during a rollout."
  type        = string
  default     = "10.20.0.0/22"
}

variable "domains" {
  description = "Public host names. `api` is the address of the gateway. `admin` serves the web UI and the usage API on a host name of its own; without it, the API host serves both, and `/ui/`, `/api/` and `/auth/` go to the admin role."
  type = object({
    api   = string
    admin = optional(string)
  })
}

variable "migrate_timeout" {
  description = "How long the migrate job may run, in seconds with the unit `s`. A day is the most Cloud Run allows for a job. An index on a table of hundreds of gigabytes takes hours."
  type        = string
  default     = "86400s"
}

variable "admin_allowed_cidrs" {
  description = "Networks that may reach the admin host, such as the company VPN. Empty means everyone who can sign in."
  type        = list(string)
  default     = []

  validation {
    condition     = length(var.admin_allowed_cidrs) <= 100
    error_message = "At most 100 ranges, which are 20 Cloud Armor rules."
  }
}

variable "api_allowed_cidrs" {
  description = "Networks that may reach the API host, such as the company's proxy and the runners of its pipelines. Empty means everyone with a valid token. Allowed networks have no limit per address, because a proxy sends thousands of people from a few addresses and the gateway limits each person itself."
  type        = list(string)
  default     = []

  validation {
    condition     = length(var.api_allowed_cidrs) <= 100
    error_message = "At most 100 ranges, which are 20 Cloud Armor rules."
  }
}

variable "extra_paths" {
  description = "Paths of the API host that go to a backend service of your own, such as a download page that shares the address. Each names the paths (`/static/*`) and the ID of the backend service, which brings its own security policy."
  type = list(object({
    paths           = list(string)
    backend_service = string
  }))
  default = []
}

variable "requests_per_minute_per_ip" {
  description = "Requests one address may send per minute. A whole office can share one address, so this only stops floods. The gateway limits single users itself."
  type        = number
  default     = 12000
}

# --- Operations --------------------------------------------------------------

variable "notification_channels" {
  description = "Cloud Monitoring channels for alerts, as projects/PROJECT/notificationChannels/ID."
  type        = list(string)
  default     = []
}

variable "github" {
  description = "Repository whose workflows may deploy, by numeric ID, because names can be taken over. Null creates no access for CI."
  type = object({
    repository_id = string
    environment   = string
  })
  default = null
}

variable "scim" {
  description = "Open `/scim/v2/` for the identity provider that provisions users and groups, see docs/guides. `allowed_cidrs` narrows it to the provider's networks; empty allows every address, and the gateway still checks the token of each call."
  type = object({
    enabled       = optional(bool, false)
    allowed_cidrs = optional(list(string), [])
  })
  default = {}
}

variable "stored_content" {
  description = "Set this where the config has `store.content` other than `none`. The admin role then gets the sealing keys too, because it opens stored prompts and answers for a reader. Add `admin` to the roles of each sealing key in `secrets` as well."
  type        = bool
  default     = false

  validation {
    condition     = !var.stored_content || alltrue([for name, roles in var.secrets : contains(roles, "admin") if startswith(name, "sealing-")])
    error_message = "With stored content the admin role opens what serve sealed. Add `admin` to the roles of every `sealing-*` secret."
  }
}
