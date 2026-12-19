# The policies are rendered by the real provider, without an account.
provider "aws" {
  region                      = "us-east-1"
  access_key                  = "test"
  secret_key                  = "test"
  skip_credentials_validation = true
  skip_requesting_account_id  = true
  skip_metadata_api_check     = true
}

variables {
  account_id      = "111122223333"
  region          = "us-east-1"
  google_subjects = { serve = "100000000000000000001", worker = "100000000000000000002" }
}

run "trust" {
  command = plan

  assert {
    condition = jsondecode(data.aws_iam_policy_document.trust.json).Statement[0].Condition.StringEquals == {
      "accounts.google.com:sub"  = ["100000000000000000001", "100000000000000000002"]
      "accounts.google.com:aud"  = ["100000000000000000001", "100000000000000000002"]
      "accounts.google.com:oaud" = "sts.amazonaws.com"
    }
    error_message = "The role may only trust the two service accounts, with our audience."
  }

  assert {
    condition     = !strcontains(data.aws_iam_policy_document.bedrock.json, "PutAccountDataRetention")
    error_message = "The gateway must not be able to change the retention mode."
  }
}

run "addresses_are_refused" {
  command = plan

  variables {
    google_subjects = { serve = "aigw-serve@example-project.iam.gserviceaccount.com" }
  }

  expect_failures = [var.google_subjects]
}
