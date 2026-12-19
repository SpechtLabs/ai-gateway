mock_provider "azuread" {
  mock_resource "azuread_application" {
    defaults = { id = "/applications/00000000-0000-0000-0000-000000000001", client_id = "00000000-0000-0000-0000-000000000002" }
  }
  mock_resource "azuread_service_principal" {
    defaults = { object_id = "00000000-0000-0000-0000-000000000003" }
  }
}

mock_provider "azurerm" {
  mock_resource "azurerm_role_definition" {
    defaults = { role_definition_resource_id = "/subscriptions/00000000-0000-0000-0000-000000000000/providers/Microsoft.Authorization/roleDefinitions/00000000-0000-0000-0000-000000000004" }
  }
}

mock_provider "random" {
  mock_resource "random_uuid" {
    defaults = { result = "00000000-0000-0000-0000-000000000005" }
  }
}

variables {
  tenant_id       = "00000000-0000-0000-0000-000000000000"
  subscription_id = "00000000-0000-0000-0000-000000000000"
  admin_url       = "https://ai-admin.example.com"
  google_subjects = { serve = "100000000000000000001", worker = "100000000000000000002", admin = "100000000000000000003" }
  role_groups     = { engineering = ["00000000-0000-0000-0000-000000000006"] }
  foundry_resources = {
    gpt    = { id = "/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/example/providers/Microsoft.CognitiveServices/accounts/example-gpt", models = "openai" }
    claude = { id = "/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/example/providers/Microsoft.CognitiveServices/accounts/example-claude", models = "all" }
  }
}

run "apply" {
  assert {
    condition     = azuread_service_principal.login.app_role_assignment_required
    error_message = "Anyone in the tenant could sign in."
  }

  assert {
    condition     = azuread_application_federated_identity_credential.login.subject == var.google_subjects.admin
    error_message = "Only the admin role signs people in."
  }
}

run "unknown_role" {
  command = plan

  variables {
    role_groups = { marketing = ["00000000-0000-0000-0000-000000000006"] }
  }

  expect_failures = [var.role_groups]
}
