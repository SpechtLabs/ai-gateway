variable "account_id" {
  description = "Account to apply this in. Protects against the wrong credentials."
  type        = string
}

variable "region" {
  description = "Region the gateway calls."
  type        = string
}

variable "name" {
  description = "Name of the role."
  type        = string
  default     = "aigw"
}

variable "google_subjects" {
  description = "Numeric IDs of the Google service accounts that may take on the role: those of serve and worker, from the output `google_subjects` of deploy/terraform."
  type        = map(string)

  validation {
    condition     = length(var.google_subjects) > 0 && alltrue([for id in values(var.google_subjects) : can(regex("^[0-9]{15,30}$", id))])
    error_message = "Use the numeric unique IDs, not the addresses. An address can be deleted and taken again."
  }
}

variable "token_audience" {
  description = "Audience the gateway asks Google to put into the token."
  type        = string
  default     = "sts.amazonaws.com"
}

variable "models" {
  description = "Model IDs the gateway may call, with * as wildcard, such as anthropic.claude-*. Keep it to one family in the account with zero data retention."
  type        = list(string)
  default     = ["*"]
}

variable "enable_mantle" {
  description = "Allow the bedrock-mantle endpoint, which some GPT models need."
  type        = bool
  default     = true
}

variable "web_search_gateway_arn" {
  description = "AgentCore gateway for web search. Null turns it off."
  type        = string
  default     = null
}
