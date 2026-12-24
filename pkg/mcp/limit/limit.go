// Package limit bounds how many tools of an MCP server one person calls
// within a minute, across all replicas.
//
// A model in a loop calls a tool as fast as the server answers, and a
// server behind a shared credential sees all of it as one caller. The
// limit is per person and server, so one loop uses up one person's share
// and nobody else's.
package limit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// window is the stretch of time a limit counts in.
	window = time.Minute

	// keep is how long a count stays in the store. It outlives its
	// minute, so that a replica with a slow clock still finds it.
	keep = 2 * window
)

// Reason is the reason of a call that was refused because the person had
// used up their calls of the minute.
const Reason = "rate_limited"

// Limiter counts calls. It is safe for concurrent use.
type Limiter struct {
	tally  state.Tally
	limits map[string]int
	clock  func() time.Time
}

// Option changes how a limiter is built.
type Option func(*Limiter)

// WithClock replaces the clock.
func WithClock(clock func() time.Time) Option {
	return func(limiter *Limiter) { limiter.clock = clock }
}

// New returns a limiter with the calls per minute of each server. A
// server that is not in limits has none.
func New(tally state.Tally, limits map[string]int, options ...Option) *Limiter {
	limiter := &Limiter{tally: tally, limits: limits, clock: time.Now}
	for _, option := range options {
		option(limiter)
	}

	return limiter
}

// Verdict is what the limiter says about one call.
type Verdict struct {
	// Over is true for a call beyond the limit.
	Over bool

	// Limit is the calls per minute the server has for one person.
	Limit int

	// Wait is how long until the next minute begins.
	Wait time.Duration
}

// Call counts one call of the person at the server and says whether it
// is within the limit. A store that can't be reached lets the call
// through: a limit protects a server from too many calls, and losing it
// for a while is better than losing every tool.
func (limiter *Limiter) Call(ctx context.Context, user, server string) Verdict {
	limit := limiter.limits[server]
	if limit <= 0 {
		return Verdict{}
	}

	now := limiter.clock()
	minute := now.Unix() / int64(window/time.Second)

	// The key names no person.
	digest := sha256.Sum256([]byte(user))
	key := "mcp:" + server + ":" + hex.EncodeToString(digest[:16]) + ":" + strconv.FormatInt(minute, 10)

	count, hitErr := limiter.tally.Hit(ctx, key, keep)
	if hitErr != nil || count <= int64(limit) {
		return Verdict{Limit: limit}
	}

	return Verdict{Over: true, Limit: limit, Wait: time.Unix((minute+1)*int64(window/time.Second), 0).Sub(now)}
}
