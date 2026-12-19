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
  description = "Host names: `api` and `admin`."
  type        = map(string)
}

variable "services" {
  description = "Cloud Run service behind each host name, with the same keys."
  type        = map(string)
}

variable "admin_allowed_cidrs" {
  description = "Networks that may reach the admin host. Empty allows all."
  type        = list(string)
}

variable "requests_per_minute_per_ip" {
  description = "Requests one address may send per minute."
  type        = number
}
