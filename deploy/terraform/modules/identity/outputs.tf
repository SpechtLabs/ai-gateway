output "emails" {
  description = "Addresses, by role."
  value       = { for role, account in google_service_account.this : role => account.email }
}

output "unique_ids" {
  description = "Numeric IDs, by role. Other clouds trust these, because an address can be deleted and taken again."
  value       = { for role, account in google_service_account.this : role => account.unique_id }
}

output "service_account_ids" {
  description = "Resource names, by role."
  value       = { for role, account in google_service_account.this : role => account.name }
}
