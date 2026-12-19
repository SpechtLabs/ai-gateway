# The role the gateway takes on to call Bedrock. It trusts two Google service
# accounts by their numeric IDs, so there is no AWS key anywhere.

data "aws_partition" "current" {}

locals {
  partition = data.aws_partition.current.partition
  subjects  = values(var.google_subjects)
}

# AWS knows accounts.google.com already; it needs no identity provider here.
# For service account tokens, AWS compares `aud` with the token's azp, which is
# the numeric ID again, and `oaud` with the audience we asked for. Without the
# check on `oaud`, a token made for another service would be accepted too.
data "aws_iam_policy_document" "trust" {
  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]

    principals {
      type        = "Federated"
      identifiers = ["accounts.google.com"]
    }

    condition {
      test     = "StringEquals"
      variable = "accounts.google.com:sub"
      values   = local.subjects
    }

    condition {
      test     = "StringEquals"
      variable = "accounts.google.com:aud"
      values   = local.subjects
    }

    condition {
      test     = "StringEquals"
      variable = "accounts.google.com:oaud"
      values   = [var.token_audience]
    }
  }
}

data "aws_iam_policy_document" "bedrock" {
  # A profile sends the request to a model in another region, so the model is
  # allowed in every region. The ARN without a region is the global profile's.
  statement {
    sid     = "CallModels"
    actions = ["bedrock:InvokeModel", "bedrock:InvokeModelWithResponseStream"]

    resources = flatten([
      for model in var.models : [
        "arn:${local.partition}:bedrock:*::foundation-model/${model}",
        "arn:${local.partition}:bedrock:::foundation-model/${model}",
        "arn:${local.partition}:bedrock:${var.region}:${var.account_id}:inference-profile/*.${model}",

        # Their names say nothing about the model, which is checked above.
        "arn:${local.partition}:bedrock:${var.region}:${var.account_id}:application-inference-profile/*",
      ]
    ])
  }

  # The Responses API is also checked against the account's project.
  statement {
    sid       = "CallModelsInProject"
    actions   = ["bedrock:InvokeModel", "bedrock:InvokeModelWithResponseStream"]
    resources = ["arn:${local.partition}:bedrock:${var.region}:${var.account_id}:project/*"]
  }

  dynamic "statement" {
    for_each = var.enable_mantle ? [1] : []

    content {
      sid       = "CallModelsOnMantle"
      actions   = ["bedrock-mantle:CreateInference"]
      resources = ["arn:${local.partition}:bedrock-mantle:${var.region}:${var.account_id}:project/*"]
    }
  }

  # What the worker reads to prove that nothing is stored.
  statement {
    sid = "ProveRetention"

    actions = concat(
      [
        "bedrock:GetAccountDataRetention",
        "bedrock:GetProject",
        "bedrock:GetModelInvocationLoggingConfiguration",
      ],
      var.enable_mantle ? ["bedrock-mantle:GetAccountDataRetention", "bedrock-mantle:GetProject"] : [],
    )

    resources = ["*"]
  }

  # Prices, quotas, and the regions behind a profile.
  statement {
    sid = "ReadCatalog"

    actions = [
      "bedrock:GetFoundationModel",
      "bedrock:GetInferenceProfile",
      "bedrock:ListFoundationModels",
      "bedrock:ListInferenceProfiles",
      "pricing:GetProducts",
      "servicequotas:GetServiceQuota",
      "servicequotas:ListServiceQuotas",
    ]

    resources = ["*"]
  }

  dynamic "statement" {
    for_each = var.web_search_gateway_arn == null ? [] : [var.web_search_gateway_arn]

    content {
      sid       = "SearchTheWeb"
      actions   = ["bedrock-agentcore:InvokeGateway"]
      resources = [statement.value]
    }
  }
}

resource "aws_iam_role" "this" {
  name                 = var.name
  description          = "AI gateway on Google Cloud"
  assume_role_policy   = data.aws_iam_policy_document.trust.json
  max_session_duration = 3600
}

resource "aws_iam_role_policy" "bedrock" {
  name   = "bedrock"
  role   = aws_iam_role.this.id
  policy = data.aws_iam_policy_document.bedrock.json
}
