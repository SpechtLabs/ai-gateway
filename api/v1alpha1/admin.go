package v1alpha1

import "time"

// Me is the person who is signed in.
type Me struct {
	// User is the ID.
	User string `json:"user"`

	// Name is for display.
	Name string `json:"name"`

	// Groups come from the token.
	Groups []string `json:"groups"`

	// Role is `user`, `viewer` or `admin`.
	Role string `json:"role"`
}

// Budget is the state of one budget of a user.
type Budget struct {
	// Name is from the configuration.
	Name string `json:"name"`

	// Models is the model group it counts. Empty means every model.
	Models string `json:"models,omitempty"`

	// SpentMicros is what was spent in this window.
	SpentMicros int64 `json:"spentMicros"`

	// LimitMicros includes temporary grants.
	LimitMicros int64 `json:"limitMicros"`

	// Unlimited is set when the budget doesn't apply to the user.
	Unlimited bool `json:"unlimited,omitempty"`

	// GrantedMicros is the part that comes from temporary grants.
	GrantedMicros int64 `json:"grantedMicros,omitempty"`

	// ResetsAt is when the window ends. It is missing for a session window
	// that isn't open.
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
}

// BudgetList holds every budget of a user.
type BudgetList struct {
	// User is the ID.
	User string `json:"user"`

	// Items are in the configured order.
	Items []Budget `json:"items"`
}

// Grant is extra money for one user until a window ends.
type Grant struct {
	// ID is unique.
	ID string `json:"id"`

	// User is the ID.
	User string `json:"user"`

	// Budget is the budget's name.
	Budget string `json:"budget"`

	// AmountMicros is added to the limit.
	AmountMicros int64 `json:"amountMicros"`

	// Reason is required.
	Reason string `json:"reason"`

	// CreatedBy is the admin's ID.
	CreatedBy string `json:"createdBy"`

	// CreatedAt is when it was given.
	CreatedAt time.Time `json:"createdAt"`

	// ExpiresAt is the end of the window.
	ExpiresAt time.Time `json:"expiresAt"`
}

// GrantList lists grants.
type GrantList struct {
	// Items are the newest first.
	Items []Grant `json:"items"`
}

// User is someone who signed in at least once.
type User struct {
	// ID is `issuer:user`.
	ID string `json:"id"`

	// Name is for display.
	Name string `json:"name,omitempty"`

	// Groups are from the last token.
	Groups []string `json:"groups"`

	// FirstSeen is the first request.
	FirstSeen time.Time `json:"firstSeen"`

	// LastSeen is the last request.
	LastSeen time.Time `json:"lastSeen"`

	// Blocked is set when an admin blocked the user.
	Blocked bool `json:"blocked"`

	// BlockReason says why.
	BlockReason string `json:"blockReason,omitempty"`

	// EstimatedRequests counts requests of the last 7 days whose cost is
	// only an estimate. Many of them can mean that someone hangs up early on
	// purpose.
	EstimatedRequests int64 `json:"estimatedRequests"`
}

// UserList is a page of users.
type UserList struct {
	// Items are sorted by name.
	Items []User `json:"items"`

	// NextPage is empty at the end.
	NextPage string `json:"nextPage,omitempty"`
}

// Upstream is the health of one upstream.
type Upstream struct {
	// Name is from the configuration.
	Name string `json:"name"`

	// Type is the provider.
	Type string `json:"type"`

	// Residency is where it processes data.
	Residency string `json:"residency"`

	// Retention is what it was proven to keep.
	Retention string `json:"retention"`

	// ProvenBy says how.
	ProvenBy string `json:"provenBy,omitempty"`

	// ProvenAt is when the provider last answered.
	ProvenAt *time.Time `json:"provenAt,omitempty"`

	// SkippedUntil is set for models that are out after errors.
	Skipped []SkippedModel `json:"skipped,omitempty"`

	// Pools are the token quotas.
	Pools []Pool `json:"pools,omitempty"`
}

// SkippedModel is a model that is out at an upstream after errors.
type SkippedModel struct {
	// Model is the configured name.
	Model string `json:"model"`

	// Until is when it is tried again.
	Until time.Time `json:"until"`
}

// Pool is a token quota.
type Pool struct {
	// Model is the configured name.
	Model string `json:"model"`

	// Used is what counts right now.
	Used int64 `json:"used"`

	// Limit is the most per minute.
	Limit int64 `json:"limit"`

	// ConfiguredLimit is higher than Limit while the gateway is careful
	// after a surprising 429.
	ConfiguredLimit int64 `json:"configuredLimit"`
}

// UpstreamList lists every upstream.
type UpstreamList struct {
	// Items are sorted by name.
	Items []Upstream `json:"items"`
}

// AuditEntry records what an admin did.
type AuditEntry struct {
	// At is when.
	At time.Time `json:"at"`

	// Actor is the admin's ID.
	Actor string `json:"actor"`

	// Action is such as `user.block`.
	Action string `json:"action"`

	// Target is what it was done to.
	Target string `json:"target"`

	// Details depend on the action.
	Details map[string]string `json:"details,omitempty"`
}

// AuditList is a page of entries.
type AuditList struct {
	// Items are the newest first.
	Items []AuditEntry `json:"items"`

	// NextPage is empty at the end.
	NextPage string `json:"nextPage,omitempty"`
}

// Model is a model the caller may use.
type Model struct {
	// Name is what to send as `model`.
	Name string `json:"name"`

	// DisplayName is for people.
	DisplayName string `json:"displayName"`

	// ContextWindow is in tokens. 0 means unknown.
	ContextWindow int64 `json:"contextWindow,omitempty"`

	// MaxOutput is in tokens. 0 means unknown.
	MaxOutput int64 `json:"maxOutput,omitempty"`

	// Metadata is passed on from the configuration.
	Metadata map[string]any `json:"metadata,omitempty"`
}

// ModelList lists the caller's models.
type ModelList struct {
	// Items are in the configured order.
	Items []Model `json:"items"`
}

// Config is the loaded configuration, for reading.
type Config struct {
	// YAML is the file without comments. It holds references to secrets,
	// never the secrets.
	YAML string `json:"yaml"`

	// Warnings name things that don't stop the gateway, such as limits for
	// people who never signed in.
	Warnings []string `json:"warnings"`
}

// ShadowRun is one comparison of a candidate with the live gateway.
type ShadowRun struct {
	// ID is unique.
	ID string `json:"id"`

	// Tag names the candidate.
	Tag string `json:"tag"`

	// Mode is `replay`: the candidate calls no provider.
	Mode string `json:"mode"`

	// SamplePercent is the share of requests that is copied.
	SamplePercent float64 `json:"samplePercent"`

	// StartedBy is the admin's ID.
	StartedBy string `json:"startedBy"`

	// StartedAt is when it began.
	StartedAt time.Time `json:"startedAt"`

	// EndsAt is when it stops by itself.
	EndsAt time.Time `json:"endsAt"`
}

// ShadowDifference is a kind of difference.
type ShadowDifference struct {
	// Type is such as `policy`, `route`, `request`, `usage` or `cost`.
	Type string `json:"type"`

	// Summary describes it, such as `allow -> deny client_too_old`.
	Summary string `json:"summary"`

	// Count is how often it happened.
	Count int64 `json:"count"`

	// Examples are request IDs.
	Examples []string `json:"examples"`
}

// ShadowReport compares a candidate with the live gateway.
type ShadowReport struct {
	// Run is what was compared.
	Run ShadowRun `json:"run"`

	// Compared counts the requests.
	Compared int64 `json:"compared"`

	// Identical counts those without a difference.
	Identical int64 `json:"identical"`

	// Dropped counts copies that were not sent, because the candidate was
	// slow.
	Dropped int64 `json:"dropped"`

	// Failed counts copies the candidate didn't answer.
	Failed int64 `json:"failed"`

	// Differences are the most frequent first.
	Differences []ShadowDifference `json:"differences"`
}

// ShadowReportList lists the runs with their numbers.
type ShadowReportList struct {
	// Items are the newest first.
	Items []ShadowReport `json:"items"`
}

// Error is the answer to a request that failed.
type Error struct {
	// Message says what went wrong.
	Message string `json:"message"`

	// Advice says what to do.
	Advice []string `json:"advice"`
}
