# Cloud Armor for `/scim/v2/`. The identity provider calls from its own
# networks, which are not the ones people work from, so this path can't share
# the allowlist of the rest. The gateway checks the token of every call; this
# policy only keeps out what can't be a provisioning call at all.

locals {
  chunks = chunklist(var.allowed_cidrs, 5)

  # Every call carries a token, except the one that fetches it.
  token_path = "^/scim/v2/oauth/token$"
}

resource "google_compute_security_policy" "this" {
  name = var.name
  type = "CLOUD_ARMOR"

  rule {
    description = "Calls without a token"
    priority    = 900
    action      = "deny(403)"

    match {
      expr {
        expression = "!has(request.headers['authorization']) && !request.path.matches('${local.token_path}')"
      }
    }
  }

  dynamic "rule" {
    for_each = { for index, chunk in local.chunks : index => chunk }

    content {
      description = "Networks of the identity provider"
      priority    = 1000 + rule.key
      action      = "throttle"

      match {
        expr {
          expression = join(" || ", [for cidr in rule.value : "inIpRange(origin.ip, '${cidr}')"])
        }
      }

      rate_limit_options {
        conform_action = "allow"
        exceed_action  = "deny(429)"
        enforce_on_key = "IP"

        rate_limit_threshold {
          count        = var.requests_per_minute_per_ip
          interval_sec = 60
        }
      }
    }
  }

  dynamic "rule" {
    for_each = length(var.allowed_cidrs) > 0 ? [1] : []

    content {
      description = "Outside the networks of the identity provider"
      priority    = 1900
      action      = "deny(403)"

      match {
        versioned_expr = "SRC_IPS_V1"

        config {
          src_ip_ranges = ["*"]
        }
      }
    }
  }

  # Reached only without an allowlist.
  rule {
    description = "Floods from one address"
    priority    = 2000
    action      = "throttle"

    match {
      versioned_expr = "SRC_IPS_V1"

      config {
        src_ip_ranges = ["*"]
      }
    }

    rate_limit_options {
      conform_action = "allow"
      exceed_action  = "deny(429)"
      enforce_on_key = "IP"

      rate_limit_threshold {
        count        = var.requests_per_minute_per_ip
        interval_sec = 60
      }
    }
  }

  rule {
    description = "Default"
    priority    = 2147483647
    action      = "allow"

    match {
      versioned_expr = "SRC_IPS_V1"

      config {
        src_ip_ranges = ["*"]
      }
    }
  }
}
