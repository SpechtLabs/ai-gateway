# Two apps. People sign in to the first one, and it has no rights in Azure. The
# second one is the gateway itself when it calls Foundry. Neither has a secret:
# both trust the gateway's Google service accounts.

locals {
  google_issuer = "https://accounts.google.com"

  # The audience Entra expects in a token it exchanges.
  exchange_audience = "api://AzureADTokenExchange"
}

# --- Sign-in --------------------------------------------------------------------

resource "random_uuid" "role" {
  for_each = var.app_roles
}

resource "random_uuid" "scope" {}

resource "azuread_application" "login" {
  display_name                   = var.name
  sign_in_audience               = "AzureADMyOrg"
  prevent_duplicate_names        = true
  fallback_public_client_enabled = true # `aigw login` has no secret

  api {
    # Version 2 tokens have the client ID as audience, and the issuer ends in
    # /v2.0, as in the gateway's config.
    requested_access_token_version = 2

    oauth2_permission_scope {
      id                         = random_uuid.scope.result
      value                      = "access"
      type                       = "User"
      enabled                    = true
      admin_consent_display_name = "Use the AI gateway"
      admin_consent_description  = "Lets a client call the AI gateway as the signed-in user."
      user_consent_display_name  = "Use the AI gateway"
      user_consent_description   = "Lets this client call the AI gateway as you."
    }
  }

  dynamic "app_role" {
    for_each = var.app_roles

    content {
      id                   = random_uuid.role[app_role.key].result
      value                = app_role.key
      display_name         = app_role.key
      description          = app_role.value.description
      enabled              = true
      allowed_member_types = app_role.value.workloads ? ["User", "Application"] : ["User"]
    }
  }

  optional_claims {
    # Shown in the UI and the usage reports. Users are keyed by oid, which is
    # always there.
    access_token {
      name = "email"
    }

    # Tells a pipeline's token from a person's.
    access_token {
      name = "idtyp"
    }

    id_token {
      name = "email"
    }
  }

  public_client {
    redirect_uris = var.cli_redirect_uris
  }

  web {
    homepage_url  = var.admin_url
    redirect_uris = ["${var.admin_url}${var.admin_callback_path}"]
  }

  lifecycle {
    # Managed below, because it contains the app's own ID.
    ignore_changes = [identifier_uris]
  }
}

resource "azuread_application_identifier_uri" "login" {
  application_id = azuread_application.login.id
  identifier_uri = "api://${azuread_application.login.client_id}"
}

# Without the required assignment, anyone in the tenant could sign in and would
# get the default models.
resource "azuread_service_principal" "login" {
  client_id                    = azuread_application.login.client_id
  app_role_assignment_required = true
}

resource "azuread_app_role_assignment" "groups" {
  for_each = merge([
    for role, groups in var.role_groups : { for group in groups : "${role} ${group}" => { role = role, group = group } }
  ]...)

  app_role_id         = random_uuid.role[each.value.role].result
  principal_object_id = each.value.group
  resource_object_id  = azuread_service_principal.login.object_id
}

# The admin role proves itself with its Google token instead of a secret when it
# exchanges the code of a web sign-in.
resource "azuread_application_federated_identity_credential" "login" {
  application_id = azuread_application.login.id
  display_name   = "google-admin"
  description    = "The admin role on Google Cloud"
  issuer         = local.google_issuer
  subject        = var.google_subjects.admin
  audiences      = [local.exchange_audience]
}

# --- Foundry --------------------------------------------------------------------

resource "azuread_application" "foundry" {
  display_name            = "${var.name} (Foundry)"
  sign_in_audience        = "AzureADMyOrg"
  prevent_duplicate_names = true
}

resource "azuread_service_principal" "foundry" {
  client_id = azuread_application.foundry.client_id
}

resource "azuread_application_federated_identity_credential" "foundry" {
  for_each = { serve = var.google_subjects.serve, worker = var.google_subjects.worker }

  application_id = azuread_application.foundry.id
  display_name   = "google-${each.key}"
  description    = "The ${each.key} role on Google Cloud"
  issuer         = local.google_issuer
  subject        = each.value
  audiences      = [local.exchange_audience]
}

# The built-in role for all model types, Cognitive Services User, can also read
# the resource's API keys. This one can't.
resource "azurerm_role_definition" "inference" {
  name        = "${var.name} inference"
  scope       = "/subscriptions/${var.subscription_id}"
  description = "Call models, and read the resource's settings and deployments"

  permissions {
    actions      = ["Microsoft.CognitiveServices/*/read"]
    data_actions = ["Microsoft.CognitiveServices/*"]
  }

  assignable_scopes = ["/subscriptions/${var.subscription_id}"]
}

resource "azurerm_role_assignment" "foundry" {
  for_each = var.foundry_resources

  scope                = each.value.id
  principal_id         = azuread_service_principal.foundry.object_id
  principal_type       = "ServicePrincipal"
  role_definition_name = each.value.models == "openai" ? "Cognitive Services OpenAI User" : null
  role_definition_id   = each.value.models == "openai" ? null : azurerm_role_definition.inference.role_definition_resource_id
}
