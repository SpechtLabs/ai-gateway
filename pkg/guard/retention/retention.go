// Package retention enforces what providers may keep and where data may go.
//
// An upstream counts as keeping nothing only with a fresh proof: the worker
// asks the provider and publishes the answer, and without one for ten
// minutes the upstream is out. A provider call needs a Clearance, which only
// this package can give out, and the clearance is checked again right before
// the call.
//
//	retention.go  levels, proofs and requirements
//	gate.go       the Gate that gives out clearances
package retention

import (
	"context"
	"slices"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/match"
)

// MaxProofAge is how long a proof counts without being renewed.
const MaxProofAge = 10 * time.Minute

// Level says what a provider keeps.
type Level string

// The levels, from strict to loose.
const (
	// LevelNone means that the provider keeps nothing.
	LevelNone Level = "none"

	// LevelEFS means that the provider stores encrypted data only.
	LevelEFS Level = "efs"

	// LevelStandard means that the provider keeps data as it likes.
	LevelStandard Level = "standard"
)

// Proof is what a provider last said about an upstream.
type Proof struct {
	// Upstream is the configured name.
	Upstream string `json:"upstream"`

	// Level is what the provider reported.
	Level Level `json:"level"`

	// Source says how the level was found out.
	Source string `json:"source"`

	// CheckedAt is when the provider answered.
	CheckedAt time.Time `json:"checkedAt"`
}

// Prover asks a provider what it keeps.
type Prover interface {
	// Prove returns the current level and how it was found out.
	Prove(ctx context.Context) (Level, string, humane.Error)
}

// Requirement is what the rules about data demand of a request.
type Requirement struct {
	// Retention is the loosest level allowed.
	Retention Level

	// Residency is where data has to stay. Empty means anywhere.
	Residency []string

	// Allowed are the patterns of request fields and tool types that the
	// operator vouches for under zero data retention.
	Allowed []string
}

// Unknown returns the names that neither the gateway nor the operator knows
// to work with zero data retention.
func (requirement Requirement) Unknown(names []string) []string {
	var unknown []string

	for _, name := range names {
		if !match.Any(requirement.Allowed, name) {
			unknown = append(unknown, name)
		}
	}

	return unknown
}

// Require combines what the rules ask for the models of a request, each
// with the plan the policy about models gives it. The strictest wins.
func Require(plans ...policy.Plan) Requirement {
	requirement := Requirement{Retention: LevelStandard}

	for _, plan := range plans {
		switch level := plan.Retention(); {
		case level == policy.RetentionNone:
			requirement.Retention = LevelNone
		case level == policy.RetentionEFS && requirement.Retention == LevelStandard:
			requirement.Retention = LevelEFS
		}

		requirement.Allowed = append(requirement.Allowed, plan.Allowed()...)

		for _, place := range plan.Residency() {
			if !slices.Contains(requirement.Residency, place) {
				requirement.Residency = append(requirement.Residency, place)
			}
		}
	}

	return requirement
}
