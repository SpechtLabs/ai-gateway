# The alerts the plan names. The metrics are the gateway's own, so they exist
# only after the first deployment: `disable_metric_validation` lets the policies
# be created before that.

locals {
  alerts = {
    "events-waiting" = {
      title    = "Usage events wait for more than 5 minutes"
      severity = "CRITICAL"
      for      = "0s"
      query    = "max(aigw_events_oldest_seconds) > 300"
      text     = "The workers or Postgres are down. Inference continues and events wait in Valkey. The default node holds them for 27 hours at 100 requests per second, and for less at more. Proofs expire after 10 minutes without a worker, and then models that need zero data retention stop."
    }
    "workers-silent" = {
      title    = "No worker reports"
      severity = "CRITICAL"
      for      = "300s"
      query    = "absent(aigw_events_oldest_seconds)"
      text     = "No worker exports metrics, so the alert on waiting events can't fire either. Check that the workers run."
    }
    "proof-lost" = {
      title    = "An upstream lost its proof of zero data retention"
      severity = "CRITICAL"
      for      = "60s"
      query    = "min by (upstream) (aigw_proof_valid) < 1"
      text     = "Models that need `retention: none` are refused on this upstream. Find out who changed the provider's setting before you restore it."
    }
    "policy-errors" = {
      title    = "A policy fails to evaluate"
      severity = "ERROR"
      for      = "0s"
      query    = "sum(increase(aigw_policy_errors_total[5m])) > 0"
      text     = "Requests are refused while this happens. Upload the last good policy file again."
    }
    "document-invalid" = {
      title    = "The file with user limits or policies is invalid"
      severity = "WARNING"
      for      = "120s"
      query    = "max by (document) (aigw_document_invalid) > 0"
      text     = "The previous version stays active. The worker's log names the problem."
    }
    "spend-warn" = {
      title    = "Total spend passed its warning level"
      severity = "WARNING"
      for      = "0s"
      query    = "max by (window) (aigw_spend_alert{level=\"warn\"}) > 0"
      text     = "All users together. The levels are in `spendAlerts` in the config."
    }
    "spend-alert" = {
      title    = "Total spend passed its alert level"
      severity = "CRITICAL"
      for      = "0s"
      query    = "max by (window) (aigw_spend_alert{level=\"alert\"}) > 0"
      text     = "All users together. Budgets still apply to each user, so this means many users or a wrong price. Compare with the spend by model in the admin page."
    }
    "without-valkey" = {
      title    = "Requests are decided without Valkey"
      severity = "CRITICAL"
      for      = "60s"
      query    = "sum(rate(aigw_requests_degraded_total[1m])) > 0"
      text     = "Valkey doesn't answer. Each replica keeps deciding with what it last knew for 5 minutes, then it refuses every request. Restore Valkey within that time."
    }
    "valkey-evicts" = {
      title    = "Valkey may throw keys away"
      severity = "CRITICAL"
      for      = "60s"
      query    = "max by (policy) (aigw_redis_evicts) > 0"
      text     = "Its `maxmemory-policy` isn't `noeviction`. Under memory pressure it would drop reservations against budgets and usage events that wait for Postgres, without an error. Set the policy to `noeviction`."
    }
    "errors" = {
      title    = "More than 5% of requests fail"
      severity = "ERROR"
      for      = "300s"
      query    = "sum(rate(aigw_requests_total{status=~\"5..\"}[5m])) / sum(rate(aigw_requests_total[5m])) > 0.05"
      text     = "Look at aigw_upstream_errors_total by upstream and kind first."
    }
    "overhead" = {
      title    = "The gateway adds more than 15 ms at p99"
      severity = "WARNING"
      for      = "900s"
      query    = "histogram_quantile(0.99, sum by (le) (rate(aigw_request_overhead_seconds_bucket[5m]))) > 0.015"
      text     = "The target from the load estimate. Check CPU per instance and the latency of Valkey."
    }
  }

  # Google's metrics, as ratios from 0 to 1.
  resources = {
    "valkey-memory" = {
      title     = "Valkey is more than 70% full"
      filter    = "resource.type = \"memorystore.googleapis.com/Instance\" AND metric.type = \"memorystore.googleapis.com/instance/memory/maximum_utilization\" AND resource.labels.instance_id = \"${var.valkey_instance}\""
      threshold = 0.7
      text      = "At 100% Valkey refuses writes and the gateway stops, because nothing is evicted. If events are piling up, fix the workers. Otherwise choose a larger node."
    }
    "database-cpu" = {
      title     = "Postgres uses more than 85% CPU"
      filter    = "resource.type = \"cloudsql_database\" AND metric.type = \"cloudsql.googleapis.com/database/cpu/utilization\" AND resource.labels.database_id = \"${var.project_id}:${var.database_instance}\""
      threshold = 0.85
      text      = "Inference doesn't depend on it, but events will wait longer."
    }
  }
}

resource "google_monitoring_alert_policy" "gateway" {
  for_each = local.alerts

  display_name          = "${var.name}: ${each.value.title}"
  combiner              = "OR"
  severity              = each.value.severity
  notification_channels = var.notification_channels
  user_labels           = var.labels

  conditions {
    display_name = each.value.title

    condition_prometheus_query_language {
      query                     = each.value.query
      duration                  = each.value.for
      evaluation_interval       = "30s"
      disable_metric_validation = true
    }
  }

  documentation {
    content   = each.value.text
    mime_type = "text/markdown"
  }
}

resource "google_monitoring_alert_policy" "resources" {
  for_each = local.resources

  display_name          = "${var.name}: ${each.value.title}"
  combiner              = "OR"
  severity              = "ERROR"
  notification_channels = var.notification_channels
  user_labels           = var.labels

  conditions {
    display_name = each.value.title

    condition_threshold {
      filter          = each.value.filter
      comparison      = "COMPARISON_GT"
      threshold_value = each.value.threshold
      duration        = "300s"

      aggregations {
        alignment_period   = "60s"
        per_series_aligner = "ALIGN_MAX"
      }
    }
  }

  documentation {
    content   = each.value.text
    mime_type = "text/markdown"
  }
}

# --- Secrets ------------------------------------------------------------------

# Reads of secrets are logged, and somebody who is not one of the gateway's own
# service accounts reading one is an alert. A stolen provider key would
# otherwise go unnoticed.
resource "google_project_iam_audit_config" "secrets" {
  project = var.project_id
  service = "secretmanager.googleapis.com"

  audit_log_config {
    log_type = "DATA_READ"
  }
}

resource "google_logging_metric" "secret_reads" {
  name        = "${var.name}-unexpected-secret-reads"
  description = "Reads of a secret by somebody other than the gateway's service accounts."

  filter = join(" AND ", concat(
    [
      "protoPayload.serviceName=\"secretmanager.googleapis.com\"",
      "protoPayload.methodName:\"AccessSecretVersion\"",
    ],
    [for email in var.secret_readers : "protoPayload.authenticationInfo.principalEmail!=\"${email}\""],
  ))

  metric_descriptor {
    metric_kind = "DELTA"
    value_type  = "INT64"
  }
}

resource "google_monitoring_alert_policy" "secret_reads" {
  display_name          = "${var.name}: Somebody else read a secret"
  combiner              = "OR"
  severity              = "CRITICAL"
  notification_channels = var.notification_channels
  user_labels           = var.labels

  conditions {
    display_name = "Somebody else read a secret"

    condition_threshold {
      filter          = "resource.type = \"audited_resource\" AND metric.type = \"logging.googleapis.com/user/${google_logging_metric.secret_reads.name}\""
      comparison      = "COMPARISON_GT"
      threshold_value = 0
      duration        = "0s"

      aggregations {
        alignment_period   = "60s"
        per_series_aligner = "ALIGN_SUM"
      }
    }
  }

  documentation {
    content   = "The audit log of Secret Manager names who it was. If it wasn't a person you know of, replace the secret at its provider."
    mime_type = "text/markdown"
  }
}
