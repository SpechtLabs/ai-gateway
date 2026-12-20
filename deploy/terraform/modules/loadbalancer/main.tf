# Global HTTPS load balancer in front of `serve` and `admin`. There is no
# listener on port 80: a redirect would come after the client has already sent
# its token unencrypted.

resource "google_compute_global_address" "this" {
  name = var.name
}

# --- Certificates ---------------------------------------------------------------

# Proven by DNS, so the certificates exist before traffic moves here.
locals {
  # The host names that exist. Without one for admin, the API host serves the
  # web UI as well.
  hosts = { for role, host in var.domains : role => host if host != null && host != "" }
  roles = toset(["api", "admin"])

  one_address = !contains(keys(local.hosts), "admin")

  # What the admin role answers. Everything else belongs to the gateway.
  admin_paths = ["/ui", "/ui/*", "/api/*", "/auth/*"]

  # Provisioning is answered by the admin role too, behind a policy of its own.
  scim_paths = ["/scim/v2", "/scim/v2/*"]
}

resource "google_certificate_manager_dns_authorization" "this" {
  for_each = local.hosts

  name   = "${var.name}-${each.key}"
  domain = each.value
  labels = var.labels
}

resource "google_certificate_manager_certificate" "this" {
  for_each = local.hosts

  name   = "${var.name}-${each.key}"
  labels = var.labels

  managed {
    domains            = [each.value]
    dns_authorizations = [google_certificate_manager_dns_authorization.this[each.key].id]
  }
}

resource "google_certificate_manager_certificate_map" "this" {
  name   = var.name
  labels = var.labels
}

resource "google_certificate_manager_certificate_map_entry" "this" {
  for_each = local.hosts

  name         = "${var.name}-${each.key}"
  map          = google_certificate_manager_certificate_map.this.name
  hostname     = each.value
  certificates = [google_certificate_manager_certificate.this[each.key].id]
  labels       = var.labels
}

# --- Cloud Armor ----------------------------------------------------------------

# No preconfigured WAF rules on the API: prompts are full of SQL, shell commands
# and HTML, so those rules would block ordinary work. The limit per address is
# high, because an office shares one. The gateway limits each user itself.
locals {
  allowed = { api = var.api_allowed_cidrs, admin = var.admin_allowed_cidrs }

  # One expression takes five sub-expressions, so the ranges go into rules of
  # five. A request is refused when it matches none of them, which one rule
  # can only say for five ranges: more than five need the allow rules below
  # and one deny rule for the rest.
  allow_rules = merge([
    for host, cidrs in local.allowed : {
      for index, chunk in chunklist(cidrs, 5) : "${host}-${index}" => { host = host, index = index, cidrs = chunk }
    }
  ]...)
}

resource "google_compute_security_policy" "this" {
  for_each = local.roles

  name = "${var.name}-${each.key}"
  type = "CLOUD_ARMOR"

  adaptive_protection_config {
    layer_7_ddos_defense_config {
      enable = true
    }
  }

  # Networks behind a shared proxy send thousands of people from a few
  # addresses. They pass without a limit per address, because the gateway
  # limits each person itself.
  dynamic "rule" {
    for_each = { for key, rule in local.allow_rules : key => rule if rule.host == each.key }

    content {
      description = "Allowed networks"
      priority    = 1000 + rule.value.index
      action      = "allow"

      match {
        expr {
          expression = join(" || ", [for cidr in rule.value.cidrs : "inIpRange(origin.ip, '${cidr}')"])
        }
      }
    }
  }

  dynamic "rule" {
    for_each = length(local.allowed[each.key]) > 0 ? [1] : []

    content {
      description = "Outside the allowed networks"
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

# --- Backends -------------------------------------------------------------------

resource "google_compute_region_network_endpoint_group" "this" {
  for_each = local.roles

  name                  = "${var.name}-${each.key}"
  region                = var.region
  network_endpoint_type = "SERVERLESS"

  cloud_run {
    service = var.services[each.key]
  }
}

# The timeout can't be set for Cloud Run backends. It's 60 minutes, the same as
# the limit of Cloud Run itself.
resource "google_compute_backend_service" "this" {
  for_each = local.roles

  name                  = "${var.name}-${each.key}"
  load_balancing_scheme = "EXTERNAL_MANAGED"
  protocol              = "HTTPS"
  security_policy       = google_compute_security_policy.this[each.key].id

  backend {
    group = google_compute_region_network_endpoint_group.this[each.key].id
  }

  # Addresses, paths and status codes. Never bodies or headers with tokens.
  log_config {
    enable      = true
    sample_rate = 1
  }
}

# --- Provisioning ---------------------------------------------------------------

module "scim_policy" {
  source = "../scimpolicy"
  count  = var.scim.enabled ? 1 : 0

  name          = "${var.name}-scim"
  allowed_cidrs = var.scim.allowed_cidrs
}

resource "google_compute_backend_service" "scim" {
  count = var.scim.enabled ? 1 : 0

  name                  = "${var.name}-scim"
  load_balancing_scheme = "EXTERNAL_MANAGED"
  protocol              = "HTTPS"
  security_policy       = module.scim_policy[0].id

  backend {
    group = google_compute_region_network_endpoint_group.this["admin"].id
  }

  log_config {
    enable      = true
    sample_rate = 1
  }
}

resource "google_compute_url_map" "this" {
  name            = var.name
  default_service = google_compute_backend_service.this["api"].id # refuses other host names itself

  # The API host has rules of its own when it serves the web UI as well, or
  # when other services share its address, such as a collector or a download
  # page. Those bring their own backend service and security policy.
  dynamic "host_rule" {
    for_each = local.one_address || length(var.extra_paths) > 0 || var.scim.enabled ? [1] : []

    content {
      hosts        = [local.hosts["api"]]
      path_matcher = "api"
    }
  }

  dynamic "path_matcher" {
    for_each = local.one_address || length(var.extra_paths) > 0 || var.scim.enabled ? [1] : []

    content {
      name            = "api"
      default_service = google_compute_backend_service.this["api"].id

      # Before the paths of the admin role: the longest match wins anyway, and
      # this one has to keep its own policy.
      dynamic "path_rule" {
        for_each = var.scim.enabled ? [1] : []

        content {
          paths   = local.scim_paths
          service = google_compute_backend_service.scim[0].id
        }
      }

      dynamic "path_rule" {
        for_each = local.one_address ? [1] : []

        content {
          paths   = local.admin_paths
          service = google_compute_backend_service.this["admin"].id
        }
      }

      dynamic "path_rule" {
        for_each = var.extra_paths

        content {
          paths   = path_rule.value.paths
          service = path_rule.value.backend_service
        }
      }
    }
  }

  dynamic "host_rule" {
    for_each = local.one_address ? [] : [1]

    content {
      hosts        = [local.hosts["admin"]]
      path_matcher = "admin"
    }
  }

  dynamic "path_matcher" {
    for_each = local.one_address ? [] : [1]

    content {
      name            = "admin"
      default_service = google_compute_backend_service.this["admin"].id

      dynamic "path_rule" {
        for_each = var.scim.enabled ? [1] : []

        content {
          paths   = local.scim_paths
          service = google_compute_backend_service.scim[0].id
        }
      }
    }
  }
}

resource "google_compute_ssl_policy" "this" {
  name            = var.name
  profile         = "MODERN"
  min_tls_version = "TLS_1_2"
}

resource "google_compute_target_https_proxy" "this" {
  name            = var.name
  url_map         = google_compute_url_map.this.id
  certificate_map = "//certificatemanager.googleapis.com/${google_certificate_manager_certificate_map.this.id}"
  ssl_policy      = google_compute_ssl_policy.this.id

  depends_on = [google_certificate_manager_certificate_map_entry.this]
}

resource "google_compute_global_forwarding_rule" "this" {
  name                  = var.name
  target                = google_compute_target_https_proxy.this.id
  ip_address            = google_compute_global_address.this.id
  port_range            = "443"
  load_balancing_scheme = "EXTERNAL_MANAGED"
  labels                = var.labels
}
