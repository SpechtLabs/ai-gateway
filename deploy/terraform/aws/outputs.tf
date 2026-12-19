output "role_arn" {
  description = "Goes into `role` of the Bedrock upstream."
  value       = aws_iam_role.this.arn
}
