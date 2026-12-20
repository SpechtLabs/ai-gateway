variable "project_id" {
  description = "Project of the resources that are watched."
  type        = string
}

variable "name" {
  description = "Prefix of the alert names."
  type        = string
}

variable "labels" {
  description = "Labels of the alert policies."
  type        = map(string)
}

variable "notification_channels" {
  description = "Channels that get the alerts."
  type        = list(string)
}

variable "valkey_instance" {
  description = "Name of the Valkey instance."
  type        = string
}

variable "database_instance" {
  description = "Name of the Cloud SQL instance."
  type        = string
}

variable "secret_readers" {
  description = "Emails of the service accounts that read secrets as part of their work."
  type        = list(string)
}
