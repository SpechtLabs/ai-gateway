package policy

import "github.com/spechtlabs/sigil/pkg/policy"

// SecretInput is what a policy about secrets sees.
type SecretInput struct {
	// User is who is asking.
	User User `policy:"user"`

	// Client is the program that is asking.
	Client Client `policy:"client"`

	// Model is the model that was asked for.
	Model Model `policy:"model"`

	// Finding is the secret.
	Finding Finding `policy:"finding"`
}

// Finding describes a secret without showing it.
type Finding struct {
	// Detector is the kind of secret, such as `aws-key`.
	Detector string `policy:"detector"`

	// Fingerprint is the same whenever the same secret turns up. With it, a
	// policy can allow a single value that is known to be harmless.
	Fingerprint string `policy:"fingerprint"`

	// Field is where in the request it is, such as `messages` or `system`.
	Field string `policy:"field"`
}

// BlockData is what comes with a block.
type BlockData struct {
	// Message tells the user what to do.
	Message string `policy:"message"`
}

// FlagSecretData is empty. Sigil wants a type of its own for each decision.
type FlagSecretData struct{}

// RedactData is empty too.
type RedactData struct{}

var (
	block       = policy.NewDecision[BlockData]("block", "high_risk", "not_allowed")
	allowSecret = policy.NewDecision[policy.None]("allow", "known_safe", "not_a_secret")
	flagSecret  = policy.NewDecision[FlagSecretData]("flag", "secret_found", "under_review")
	redact      = policy.NewDecision[RedactData]("redact", "secret_found")
)

// SecretFinding is the kind of policies about secrets. It never changes
// after the start. Commands link it into the Sigil CLI.
var SecretFinding = policy.NewKind[SecretInput]("SecretFinding",
	policy.WithVersion(1),
	policy.WithDecisions(block, allowSecret, flagSecret, redact),
	policy.WithReasonPrecedence(reasons(block)...),
	policy.WithReasonPrecedence(reasons(allowSecret)...),
	policy.WithReasonPrecedence(reasons(flagSecret)...),
	policy.WithDefault(flagSecret.Reason("secret_found")),
	policy.WithFunc("older_than", olderThan),
	policy.WithRecoverHostPanics(),
)
