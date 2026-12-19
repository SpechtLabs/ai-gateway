output "tenant_id" {
  description = "Goes into the issuer, and into `tenantID` of the Foundry upstreams."
  value       = var.tenant_id
}

output "login_client_id" {
  description = "Goes into `audiences` of the Entra issuer and into `auth.login.clientID`."
  value       = azuread_application.login.client_id
}

output "login_scope" {
  description = "What clients request to get a token for the gateway."
  value       = "${azuread_application_identifier_uri.login.identifier_uri}/access"
}

output "foundry_client_id" {
  description = "Goes into `clientID` of the Foundry upstreams."
  value       = azuread_application.foundry.client_id
}
