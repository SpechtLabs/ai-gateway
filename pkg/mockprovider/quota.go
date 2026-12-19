package mockprovider

import "time"

// quotaWindow is how far back usage counts.
const quotaWindow = time.Minute

// quota limits the tokens per minute by Bedrock's rules: a call needs room
// for its new input and its maximum output when it starts. When it ends, that
// is corrected to what it used, with output multiplied by a weight. Input
// from the cache is free.
type quota struct {
	// TokensPerMinute is the limit. 0 means none.
	TokensPerMinute int `json:"tokensPerMinute"`

	// OutputWeight multiplies output tokens at the end of a call.
	OutputWeight int `json:"outputWeight"`

	// DefaultMaxOutput is reserved for a call without a maximum.
	DefaultMaxOutput int `json:"defaultMaxOutput"`

	reservations []*reservation
}

// reservation is the share of one call. It counts from the call's start.
type reservation struct {
	start  time.Time
	tokens int
}

// reserve returns false if the call doesn't fit.
func (quota *quota) reserve(now time.Time, input, maxOutput int) (*reservation, bool) {
	if quota.TokensPerMinute == 0 {
		return nil, true
	}

	if maxOutput == 0 {
		maxOutput = quota.DefaultMaxOutput
	}

	wanted := &reservation{start: now, tokens: input + maxOutput}
	if quota.used(now)+wanted.tokens > quota.TokensPerMinute {
		return nil, false
	}

	quota.reservations = append(quota.reservations, wanted)

	return wanted, true
}

// settle corrects a reservation to the real usage.
func (quota *quota) settle(reserved *reservation, input, output int) {
	if reserved != nil {
		reserved.tokens = input + output*quota.OutputWeight
	}
}

// used sums up the last minute and forgets what is older.
func (quota *quota) used(now time.Time) int {
	sum := 0

	var recent []*reservation

	for _, entry := range quota.reservations {
		if now.Sub(entry.start) < quotaWindow {
			recent = append(recent, entry)
			sum += entry.tokens
		}
	}

	quota.reservations = recent

	return sum
}
