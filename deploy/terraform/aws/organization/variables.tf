variable "region" {
  description = "Any enabled region. Policies of the organization are global."
  type        = string
  default     = "us-east-1"
}

variable "target_ids" {
  description = "Accounts with zero data retention. Not the management account: organization policies don't apply to it."
  type        = list(string)

  validation {
    condition     = alltrue([for id in var.target_ids : can(regex("^([0-9]{12}|ou-[a-z0-9-]+)$", id))])
    error_message = "Use account IDs or organizational unit IDs."
  }
}
