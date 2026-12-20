variable "project_id" {
  description = "Project of the services."
  type        = string
}

variable "name" {
  description = "Prefix of the service names."
  type        = string
}

variable "region" {
  description = "Region of the services."
  type        = string
}

variable "labels" {
  description = "Labels of all resources."
  type        = map(string)
}

variable "image" {
  description = "Image of the first revision."
  type        = string
}

variable "migrate_timeout" {
  description = "How long the migration job may run. Building an index on a few hundred gigabytes of usage events takes hours."
  type        = string
  default     = "86400s"
}

variable "config_object" {
  description = "Config of the first revision, as gs://bucket/object#generation."
  type        = string
}

variable "serve" {
  description = "Size and scaling of the inference role."
  type = object({
    cpu                     = string
    memory                  = string
    concurrency             = number
    min_instances           = number
    max_instances           = number
    concurrency_utilization = number
  })
}

variable "worker_instances" {
  description = "Number of workers."
  type        = number
}

variable "network_id" {
  description = "The VPC."
  type        = string
}

variable "subnet_id" {
  description = "The subnet the instances get addresses from."
  type        = string
}

variable "service_accounts" {
  description = "Service account addresses, by role."
  type        = map(string)
}

variable "valkey_ca" {
  description = "PEM certificates of Valkey's CA."
  type        = string
}

variable "database_ca" {
  description = "PEM certificates of the CA that signs the database's certificate."
  type        = string
}

variable "deletion_protection" {
  description = "Refuse to delete the services."
  type        = bool
}
