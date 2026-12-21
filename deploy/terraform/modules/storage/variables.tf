variable "project_id" {
  description = "Project, which is also the prefix of the bucket names."
  type        = string
}

variable "name" {
  description = "Prefix of the resource names."
  type        = string
}

variable "region" {
  description = "Region of the buckets, secrets and the key ring."
  type        = string
}

variable "labels" {
  description = "Labels of all resources."
  type        = map(string)
}

variable "secrets" {
  description = "Secrets to create and the roles that may read each."
  type        = map(set(string))
}

variable "service_accounts" {
  description = "Service account addresses, by role."
  type        = map(string)
}

variable "deletion_protection" {
  description = "Refuse to delete the secrets."
  type        = bool
}

variable "sealing_roles" {
  description = "Roles that may use the key that protects the sealing keys."
  type        = list(string)
  default     = ["serve"]
}
