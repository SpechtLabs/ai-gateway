variable "name" {
  description = "Name of the policy."
  type        = string
}

variable "allowed_cidrs" {
  description = "Networks the identity provider calls from. Empty allows all, which is the usual case: Microsoft publishes its ranges as the service tag `AzureActiveDirectory` and changes them every week."
  type        = list(string)
  default     = []
}

variable "requests_per_minute_per_ip" {
  description = "Requests one address may send per minute. A first sync of some thousand people sends a few requests per second."
  type        = number
  default     = 1200
}
