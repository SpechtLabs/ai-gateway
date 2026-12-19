# The second lock. Whatever the gateway believes, nobody in these accounts can
# turn on storage of prompts, not even an administrator. Set the mode to `none`
# first: this policy only forbids leaving it.

data "aws_iam_policy_document" "retention" {
  # A request that names no mode is denied as well.
  statement {
    sid       = "AccountStaysAtNone"
    effect    = "Deny"
    actions   = ["bedrock:PutAccountDataRetention"]
    resources = ["*"]

    condition {
      test     = "StringNotEquals"
      variable = "bedrock:DataRetentionMode"
      values   = ["none"]
    }
  }

  statement {
    sid       = "AccountStaysAtNoneOnMantle"
    effect    = "Deny"
    actions   = ["bedrock-mantle:PutAccountDataRetention"]
    resources = ["*"]

    condition {
      test     = "StringNotEquals"
      variable = "bedrock-mantle:DataRetentionMode"
      values   = ["none"]
    }
  }

  # A project may name no mode, or inherit the account's, which is `none`.
  statement {
    sid       = "ProjectsStayAtNone"
    effect    = "Deny"
    actions   = ["bedrock:CreateProject", "bedrock:UpdateProject"]
    resources = ["*"]

    condition {
      test     = "StringNotEquals"
      variable = "bedrock:DataRetentionMode"
      values   = ["none", "inherit"]
    }

    condition {
      test     = "Null"
      variable = "bedrock:DataRetentionMode"
      values   = ["false"]
    }
  }

  statement {
    sid       = "ProjectsStayAtNoneOnMantle"
    effect    = "Deny"
    actions   = ["bedrock-mantle:CreateProject", "bedrock-mantle:UpdateProject"]
    resources = ["*"]

    condition {
      test     = "StringNotEquals"
      variable = "bedrock-mantle:DataRetentionMode"
      values   = ["none", "inherit"]
    }

    condition {
      test     = "Null"
      variable = "bedrock-mantle:DataRetentionMode"
      values   = ["false"]
    }
  }

  # Bedrock's own log of prompts, and the storage for Enterprise Frontier
  # Safeguards, which ends zero data retention for the whole account.
  statement {
    sid    = "NoStorageOfPrompts"
    effect = "Deny"

    actions = [
      "bedrock:PutAccountDataRetentionStorage",
      "bedrock:PutModelInvocationLoggingConfiguration",
    ]

    resources = ["*"]
  }
}

resource "aws_organizations_policy" "retention" {
  name        = "bedrock-zero-data-retention"
  description = "Bedrock keeps no prompts in these accounts"
  type        = "SERVICE_CONTROL_POLICY"
  content     = data.aws_iam_policy_document.retention.json
}

resource "aws_organizations_policy_attachment" "retention" {
  for_each = toset(var.target_ids)

  policy_id = aws_organizations_policy.retention.id
  target_id = each.value
}
