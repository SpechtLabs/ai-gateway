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
    version          = string
    edition          = string
    tier             = string
    disk_gb          = number
    retained_backups = number
  })
}

variable "network_id" {
  description = "The VPC."
  type        = string
}

variable "peering" {
  description = "ID of the private services connection."
  type        = string
}

variable "users" {
  description = "Service account addresses that may sign in, by role."
  type        = map(string)
}

variable "deletion_protection" {
  description = "Refuse to delete the instance."
  type        = bool
}
