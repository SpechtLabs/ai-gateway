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

	// Support is whom to ask for help, if the configuration names somebody.
	Support *Support `json:"support,omitempty"`

	// ContentStorage is set while the gateway keeps prompts and answers,
	// so that everybody who signs in can be told.
	ContentStorage *ContentStorage `json:"contentStorage,omitempty"`
}

// Support is whom people ask when the gateway refuses them.
type Support struct {
	// Name is what the link says, such as a team or a channel.
	Name string `json:"name"`

	// URL is where it leads: a page, a chat channel or a `mailto:` address.
	URL string `json:"url"`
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

	// StartedAt is when the window began. It is missing for a session
	// window that isn't open.
	StartedAt *time.Time `json:"startedAt,omitempty"`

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

// UserSource says how the gateway came to know a user.
type UserSource string

const (
	// UserSourceSignIn is someone who sent a request and was never sent by
	// the identity provider.
	UserSourceSignIn UserSource = "signIn"

	// UserSourceSCIM is someone the identity provider sent, who never sent
	// a request.
	UserSourceSCIM UserSource = "scim"

	// UserSourceBoth is someone the identity provider sent and who sent a
	// request.
	UserSourceBoth UserSource = "both"
)

// GroupSource says where a group comes from.
type GroupSource string

const (
	// GroupSourceSCIM is a group the identity provider sent.
	GroupSourceSCIM GroupSource = "scim"

	// GroupSourceSignIn is a group or role from the tokens of people who
	// signed in.
	GroupSourceSignIn GroupSource = "token"
)

// User is someone who sent a request, someone the identity provider sent by
// SCIM, or both.
type User struct {
	// ID is `issuer:user`. Someone who never sent a request has
	// `scim:<ID the gateway gave>` until they do.
	ID string `json:"id"`

	// Source says how the gateway came to know them.
	Source UserSource `json:"source"`

	// Active is false when the identity provider disabled or deleted the
	// account. Someone it never sent is active.
	Active bool `json:"active"`

	// ProvisionedGroups are the groups the identity provider put them in.
	ProvisionedGroups []GroupReference `json:"provisionedGroups"`

	// ExternalID is the ID the identity provider sent by SCIM.
	ExternalID string `json:"externalId,omitempty"`

	// UserName is the SCIM user name.
	UserName string `json:"userName,omitempty"`

	// LastSync is the last time the identity provider changed them. It is
	// missing for someone it never sent.
	LastSync *time.Time `json:"lastSync,omitempty"`

	// Name is for display.
	Name string `json:"name,omitempty"`

	// Groups are from the last token.
	Groups []string `json:"groups"`

	// FirstSeen is the first request. It is missing for someone who never
	// sent one.
	FirstSeen *time.Time `json:"firstSeen,omitempty"`

	// LastSeen is the last request.
	LastSeen *time.Time `json:"lastSeen,omitempty"`

	// Blocked is set when an admin blocked the user.
	Blocked bool `json:"blocked"`

	// BlockReason says why.
	BlockReason string `json:"blockReason,omitempty"`

	// EstimatedRequests counts requests of the last 7 days whose cost is
	// only an estimate. Many of them can mean that someone hangs up early on
	// purpose.
	EstimatedRequests int64 `json:"estimatedRequests"`
}

// GroupReference names a provisioned group.
type GroupReference struct {
	// ID is the group's ID in `/api/v1/groups`.
	ID string `json:"id"`

	// Name is the display name.
	Name string `json:"name"`
}

// Group is a group that rules can name: one the identity provider sent by
// SCIM, or one from the tokens of people who signed in.
type Group struct {
	// ID is the ID the gateway gave a provisioned group, and `token:<name>`
	// for a group from tokens.
	ID string `json:"id"`

	// ExternalID is the ID the identity provider has for the group. Rules
	// can name it, and it stays when the group is renamed.
	ExternalID string `json:"externalId,omitempty"`

	// Name is what rules name.
	Name string `json:"name"`

	// Source says where the group comes from.
	Source GroupSource `json:"source"`

	// Members is how many people are in it. For a group from tokens these
	// are the people whose last token had it.
	Members int `json:"members"`

	// LastSync is the last time the identity provider changed the group or
	// its members. It is missing for a group from tokens.
	LastSync *time.Time `json:"lastSync,omitempty"`

	// UsedBy are the places that name the group: keys of the configuration
	// such as `auth.adminGroups`, and rules of the policies by their kind,
	// file and line, such as `access access/main.sigil:13`.
	UsedBy []string `json:"usedBy"`
}

// GroupMember is a person in a group.
type GroupMember struct {
	// ID is the user's ID in `/api/v1/users`.
	ID string `json:"id"`

	// Name is for display.
	Name string `json:"name"`

	// Active is as in User.
	Active bool `json:"active"`
}

// GroupDetail is a group with the people in it.
type GroupDetail struct {
	Group

	// People are the members, sorted by name. A large group shows the
	// first 1,000.
	People []GroupMember `json:"people"`
}

// GroupList is every group.
type GroupList struct {
	// Items are sorted by name.
	Items []Group `json:"items"`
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

	// Mock is set for the fake provider of a development setup. Requests to
	// every other upstream reach a real provider, which bills them.
	Mock bool `json:"mock"`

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

// FilterProperty is something a filter of the search can name.
type FilterProperty struct {
	// Name is what people type.
	Name string `json:"name"`

	// Kind is `text`, `number`, `bool`, `time`, `duration` or `list`.
	Kind string `json:"kind"`

	// Description is one line about it.
	Description string `json:"description"`

	// Example is a filter that uses it.
	Example string `json:"example"`
}

// FilterPropertyList lists what a filter can name.
type FilterPropertyList struct {
	// Items are in the order to offer them in.
	Items []FilterProperty `json:"items"`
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

	// ActorName is the admin's name as they last signed in. It is missing
	// for somebody the gateway hasn't seen sending a request.
	ActorName string `json:"actorName,omitempty"`

	// Action is such as `user.block`.
	Action string `json:"action"`

	// Target is what it was done to.
	Target string `json:"target"`

	// TargetName is the name of the person, if the target is one.
	TargetName string `json:"targetName,omitempty"`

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

// Model is an entry of the model hub: a model, what it can do, what it costs
// and where it runs.
type Model struct {
	// Name is what to send as `model`.
	Name string `json:"name"`

	// DisplayName is for people.
	DisplayName string `json:"displayName"`

	// Description says in a sentence what the model is good for.
	Description string `json:"description,omitempty"`

	// Vendor is who made the model, such as `Anthropic`.
	Vendor string `json:"vendor,omitempty"`

	// Aliases are other names of the model list that a rule answers with
	// this model for the caller.
	Aliases []string `json:"aliases,omitempty"`

	// AliasOf is set for a name that a rule answers with another model for
	// the caller, and names that model. Access, limits, price and route
	// are those of that model.
	AliasOf string `json:"aliasOf,omitempty"`

	// Groups are the model groups it is in. Budgets and access name them.
	Groups []string `json:"groups,omitempty"`

	// Allowed is set when the caller may use the model.
	Allowed bool `json:"allowed"`

	// Everyone is set when people need no particular group for the model.
	Everyone bool `json:"everyone,omitempty"`

	// GrantedTo are the groups of people who may use the model.
	GrantedTo []string `json:"grantedTo,omitempty"`

	// Auto is set for a name that stands for one of several models.
	Auto *AutoModel `json:"auto,omitempty"`

	// ContextWindow is in tokens. 0 means unknown.
	ContextWindow int64 `json:"contextWindow,omitempty"`

	// MaxOutput is in tokens. 0 means unknown.
	MaxOutput int64 `json:"maxOutput,omitempty"`

	// Price is what the first upstream charges. It is missing when the
	// model has no route.
	Price *ModelPrice `json:"price,omitempty"`

	// Formats are the API formats the model speaks at its first upstream:
	// `messages`, `responses` or `chat`. The gateway translates the others.
	Formats []string `json:"formats,omitempty"`

	// WebSearch is set when the provider runs web searches itself.
	WebSearch bool `json:"webSearch,omitempty"`

	// Retires is the date the provider announced, as `2027-01-31`.
	Retires string `json:"retires,omitempty"`

	// Route are the upstreams the caller's requests would try, in order.
	Route []ModelRoute `json:"route,omitempty"`

	// RouteRule is the place of the rule that routes the model for the
	// caller, as `file:line`, and RouteReason the reason it states. Both
	// are empty when no rule routes it.
	RouteRule string `json:"routeRule,omitempty"`

	// RouteReason is the reason the rule states.
	RouteReason string `json:"routeReason,omitempty"`

	// Metadata is passed on from the configuration.
	Metadata map[string]any `json:"metadata,omitempty"`
}

// AutoModel describes how a name picks its model, once per session.
type AutoModel struct {
	// Rules are tried in order.
	Rules []AutoRule `json:"rules,omitempty"`

	// Default is the model when no rule matches.
	Default string `json:"default"`
}

// AutoRule picks a model by facts of a session's first request.
type AutoRule struct {
	// Model is the model the rule picks.
	Model string `json:"model"`

	// MaxPromptBytes matches requests up to this size. 0 matches any.
	MaxPromptBytes int64 `json:"maxPromptBytes,omitempty"`

	// Tools matches requests with tools if true, without if false.
	Tools *bool `json:"tools,omitempty"`

	// Effort matches requests that ask for one of these efforts.
	Effort []string `json:"effort,omitempty"`
}

// ModelPrice is in US dollars per million tokens.
type ModelPrice struct {
	// Free is set for a model that costs nothing.
	Free bool `json:"free,omitempty"`

	// Input is the price of new input.
	Input float64 `json:"input"`

	// Output is the price of output, reasoning included.
	Output float64 `json:"output"`

	// CacheRead is the price of input read from the cache.
	CacheRead float64 `json:"cacheRead"`

	// CacheWrite is the price of input written to the five minute cache.
	CacheWrite float64 `json:"cacheWrite"`

	// Tiers replace the rates of requests with a long input.
	Tiers []PriceTier `json:"tiers,omitempty"`
}

// PriceTier holds the rates above an input size.
type PriceTier struct {
	// AboveInputTokens is the input size the tier starts after.
	AboveInputTokens int64 `json:"aboveInputTokens"`

	// Input is the price of new input.
	Input float64 `json:"input"`

	// Output is the price of output.
	Output float64 `json:"output"`

	// CacheRead is the price of input read from the cache.
	CacheRead float64 `json:"cacheRead"`

	// CacheWrite is the price of input written to the five minute cache.
	CacheWrite float64 `json:"cacheWrite"`
}

// ModelRoute is one upstream a model can run at.
type ModelRoute struct {
	// Upstream is the configured name.
	Upstream string `json:"upstream"`

	// Type is the provider.
	Type string `json:"type"`

	// Residency is where it processes data.
	Residency string `json:"residency"`

	// Retention is what it was proven to keep.
	Retention string `json:"retention"`

	// Formats are the API formats the model speaks there.
	Formats []string `json:"formats,omitempty"`

	// Price is what this upstream charges.
	Price *ModelPrice `json:"price,omitempty"`

	// SkippedUntil is set while the model is out there after errors.
	SkippedUntil *time.Time `json:"skippedUntil,omitempty"`

	// ModelID is the string the provider receives. Only viewers and
	// admins get it.
	ModelID string `json:"modelId,omitempty"`

	// Pool is the token quota. Only viewers and admins get it.
	Pool *Pool `json:"pool,omitempty"`
}

// ModelList lists the models of the hub.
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

	// Code names the problem for programs, where there is a name for it:
	// `account_deactivated` or `account_not_provisioned`.
	Code string `json:"code,omitempty"`
}
