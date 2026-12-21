package retention

import (
	"fmt"
	"sync/atomic"
	"time"
)

// Clearance allows one request to go to one upstream. The zero value allows
// nothing.
type Clearance struct {
	upstream    string
	requirement Requirement
	level       Level
	source      string
}

// Upstream is the only upstream the clearance is for.
func (clearance Clearance) Upstream() string {
	return clearance.upstream
}

// Level is what the upstream was proven to keep when it was cleared.
func (clearance Clearance) Level() Level {
	return clearance.level
}

// Source says how that was found out.
func (clearance Clearance) Source() string {
	return clearance.source
}

// Gate checks upstreams against requirements.
type Gate struct {
	residency map[string]string
	clock     func() time.Time
	proofs    atomic.Pointer[map[string]Proof]
}

// Option configures a Gate.
type Option func(*Gate)

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(gate *Gate) { gate.clock = clock }
}

// NewGate returns a gate without proofs. The map holds the residency of every
// upstream by name.
func NewGate(residency map[string]string, options ...Option) *Gate {
	gate := &Gate{residency: residency, clock: time.Now}
	for _, option := range options {
		option(gate)
	}

	gate.proofs.Store(&map[string]Proof{})

	return gate
}

// Update replaces all proofs.
func (gate *Gate) Update(proofs []Proof) {
	byUpstream := make(map[string]Proof, len(proofs))
	for _, proof := range proofs {
		byUpstream[proof.Upstream] = proof
	}

	gate.proofs.Store(&byUpstream)
}

// Clear returns a clearance, or the reason why the upstream is not allowed.
func (gate *Gate) Clear(upstream string, requirement Requirement) (Clearance, string) {
	for _, residency := range requirement.Residency {
		if gate.residency[upstream] != residency {
			return Clearance{}, fmt.Sprintf("data has to stay in %q", residency)
		}
	}

	level, source := gate.level(upstream)
	if !satisfies(level, requirement.Retention) {
		return Clearance{}, fmt.Sprintf("retention %q is not proven", requirement.Retention)
	}

	return Clearance{upstream: upstream, requirement: requirement, level: level, source: source}, ""
}

// Elsewhere names the region the data has to stay in, if the upstream is
// outside it. Clear refuses such an upstream before it looks at anything
// else.
func (gate *Gate) Elsewhere(upstream string, requirement Requirement) (string, bool) {
	for _, residency := range requirement.Residency {
		if gate.residency[upstream] != residency {
			return residency, true
		}
	}

	return "", false
}

// StillValid checks a clearance again, because a proof can expire between the
// decision and the call.
func (gate *Gate) StillValid(clearance Clearance) bool {
	if clearance.upstream == "" {
		return false
	}

	_, reason := gate.Clear(clearance.upstream, clearance.requirement)

	return reason == ""
}

// level returns what the upstream is proven to keep right now.
func (gate *Gate) level(upstream string) (Level, string) {
	proof, exists := (*gate.proofs.Load())[upstream]
	if !exists || gate.clock().Sub(proof.CheckedAt) > MaxProofAge {
		return LevelStandard, ""
	}

	return proof.Level, proof.Source
}

func satisfies(actual, required Level) bool {
	switch required {
	case LevelStandard:
		return true
	case LevelEFS:
		return actual == LevelEFS || actual == LevelNone
	case LevelNone:
		return actual == LevelNone
	default:
		return false
	}
}
