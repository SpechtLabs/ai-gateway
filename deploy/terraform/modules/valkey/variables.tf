variable "project_id" {
  description = "Project of the instance."
  type        = string
}

variable "name" {
  description = "Name of the instance."
  type        = string
}

variable "region" {
  description = "Region of the instance."
  type        = string
}

variable "labels" {
  description = "Labels of the instance."
  type        = map(string)
}

variable "settings" {
  description = "Version and size."
  type = object({
    engine_version = string
    node_type      = string
    replicas       = number
  })
}

variable "network_id" {
  description = "The VPC."
  type        = string
}

variable "connection_policy" {
  description = "ID of the service connection policy."
  type        = string
}

variable "deletion_protection" {
  description = "Refuse to delete the instance."
  type        = bool
}
