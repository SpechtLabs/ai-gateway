variable "name" {
  description = "Prefix of the resource names."
  type        = string
}

variable "region" {
  description = "Region of the Cloud Run services."
  type        = string
}

variable "labels" {
  description = "Labels of the resources that take them."
  type        = map(string)
}

variable "domains" {
  description = "Host names: `api`, and `admin` if the web UI has its own."
  type = object({
    api   = string
    admin = optional(string)
  })
}

variable "services" {
  description = "Cloud Run service behind each host name, with the same keys."
  type        = map(string)
}

variable "admin_allowed_cidrs" {
  description = "Networks that may reach the admin host. Empty allows all."
  type        = list(string)
}

variable "api_allowed_cidrs" {
  description = "Networks that may reach the API host. Empty allows all."
  type        = list(string)
}

variable "extra_paths" {
  description = "Paths of the API host that go to another backend service."
  type = list(object({
    paths           = list(string)
    backend_service = string
  }))
}

variable "requests_per_minute_per_ip" {
  description = "Requests one address may send per minute."
  type        = number
}

variable "scim" {
  description = "Open `/scim/v2/` for the identity provider that provisions users and groups. It calls from its own networks, so the path gets a policy of its own instead of the allowlists."
  type = object({
    enabled       = optional(bool, false)
    allowed_cidrs = optional(list(string), [])
  })
  default = {}
}
