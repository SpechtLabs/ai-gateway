variable "name" {
  description = "Prefix of the repository name."
  type        = string
}

variable "region" {
  description = "Region of the repository."
  type        = string
}

variable "labels" {
  description = "Labels of the repository."
  type        = map(string)
}
