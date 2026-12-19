variable "tenant_id" {
  description = "Entra tenant."
  type        = string
}

variable "subscription_id" {
  description = "Subscription of the Foundry resources."
  type        = string
}

variable "name" {
  description = "Prefix of the app names people see at sign-in."
  type        = string
  default     = "AI Gateway"
}

variable "admin_url" {
  description = "Public address of the admin role, without a trailing slash."
  type        = string

  validation {
    condition     = can(regex("^https://[^/]+$", var.admin_url))
    error_message = "Use https://host, without a path."
  }
}

variable "admin_callback_path" {
  description = "Path the web sign-in returns to."
  type        = string
  default     = "/auth/callback"
}

variable "cli_redirect_uris" {
  description = "Where `aigw login` and other command line clients receive the browser's answer."
  type        = list(string)
  default     = ["http://localhost:8765/callback"]
}

variable "app_roles" {
  description = "Roles in the token. The gateway's config calls them groups. People without any role can't sign in, so add one, such as `member`, for those who should only get the default models."
  type = map(object({
    description = string
    workloads   = optional(bool, false) # other apps can hold the role too
  }))
  default = {
    engineering = { description = "Engineering" }
    security    = { description = "Security" }
    sales       = { description = "Sales" }
    admin       = { description = "Blocks users, changes grants, starts shadow runs" }
    viewer      = { description = "Reads everyone's usage" }
    ci          = { description = "Pipelines and services", workloads = true }
  }
}

variable "role_groups" {
  description = "Object IDs of the Entra groups that get each role. Assign the groups that contain the people directly: Entra ignores nested groups."
  type        = map(list(string))
  default     = {}

  validation {
    condition     = length(setsubtract(keys(var.role_groups), keys(var.app_roles))) == 0
    error_message = "Every role here has to exist in app_roles."
  }
}

variable "google_subjects" {
  description = "Numeric IDs of the Google service accounts, from the output `google_subjects` of deploy/terraform."
  type = object({
    serve  = string
    worker = string
    admin  = string
  })

  validation {
    condition     = alltrue([for id in values(var.google_subjects) : can(regex("^[0-9]{15,30}$", id))])
    error_message = "Use the numeric unique IDs, not the addresses."
  }
}

variable "foundry_resources" {
  description = "Foundry resources the gateway may call, by any name. `openai` is enough for GPT. Claude and other models need `all`."
  type = map(object({
    id     = string
    models = string
  }))

  validation {
    condition     = alltrue([for resource in values(var.foundry_resources) : contains(["openai", "all"], resource.models)])
    error_message = "models is openai or all."
  }
}
