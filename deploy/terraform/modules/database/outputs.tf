output "instance_name" {
  description = "Name of the instance."
  value       = google_sql_database_instance.this.name
}

output "address" {
  description = "Private host and port."
  value       = "${google_sql_database_instance.this.private_ip_address}:5432"
}

output "database" {
  description = "Name of the database."
  value       = google_sql_database.this.name
}

output "usernames" {
  description = "Postgres logins, by role."
  value       = { for role, user in google_sql_user.this : role => user.name }
}

output "ca_certificate" {
  description = "PEM certificate that signs the server's certificate. It is public."
  value       = one(google_sql_database_instance.this.server_ca_cert[*].cert)
}

output "migrating_logins" {
  description = "Logins that may create the tables."
  value       = [for user in google_sql_user.this : user.name if contains(coalesce(user.database_roles, []), "cloudsqlsuperuser")]
}
