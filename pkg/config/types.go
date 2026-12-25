// Package config defines the gateway's configuration: its types, its
// defaults and its validation. Every key that exists here has an effect; a
// key the gateway doesn't know stops it from starting.
//
//	types.go     the sections and their fields
//	validate.go  the checks across sections
//	file/        loads the configuration from YAML files
package config

import "time"

// UpstreamType names a kind of provider.
type UpstreamType string

// The kinds of provider an upstream can be.
const (
	// UpstreamAnthropic is Anthropic's own API.
	UpstreamAnthropic UpstreamType = "anthropic"

	// UpstreamVercel is the Vercel AI Gateway.
	UpstreamVercel UpstreamType = "vercel"

	// UpstreamBedrock is AWS Bedrock.
	UpstreamBedrock UpstreamType = "bedrock"

	// UpstreamFoundry is Azure AI Foundry.
	UpstreamFoundry UpstreamType = "foundry"

	// UpstreamOracle is Oracle Cloud's generative AI service.
	UpstreamOracle UpstreamType = "oracle"

	// UpstreamMock is the fake provider of cmd/aigw-mock. It is only
	// accepted in development.
	UpstreamMock UpstreamType = "mock"
)

// Config is the whole configuration.
type Config struct {
	// Development allows settings that are unsafe in production: mock
	// upstreams, issuers without TLS, and upstreams without credentials.
	Development bool `mapstructure:"development"`

	// Server configures the HTTP server of the `serve` role.
	Server Server `mapstructure:"server"`

	// Worker configures the background jobs of the `worker` role.
	Worker Worker `mapstructure:"worker"`

	// Admin configures the `admin` role: the web UI and the usage API.
	Admin Admin `mapstructure:"admin"`

	// State configures the shared state in Redis.
	State State `mapstructure:"state"`

	// Store configures the database of the `admin` and `worker` roles.
	Store Store `mapstructure:"store"`

	// Auth says whose tokens the gateway accepts.
	Auth Auth `mapstructure:"auth"`

	// SCIM is the server an identity provider sends users and groups to.
	SCIM SCIM `mapstructure:"scim"`

	// Upstreams are the places models run, by name.
	Upstreams map[string]Upstream `mapstructure:"upstreams"`

	// Routes pick the upstreams of a model. The first match wins.
	Routes []Route `mapstructure:"routes"`

	// Failover says when a request moves to the next upstream.
	Failover Failover `mapstructure:"failover"`

	// Sealing holds the keys for encrypted content that passes through
	// clients.
	Sealing Sealing `mapstructure:"sealing"`

	// DataPolicies restrict where data may go. Every matching rule applies.
	DataPolicies []DataPolicy `mapstructure:"dataPolicies"`

	// ModelGroups name sets of models, as patterns.
	ModelGroups map[string][]string `mapstructure:"modelGroups"`

	// ModelAccess decides who may use which model groups.
	ModelAccess ModelAccess `mapstructure:"modelAccess"`

	// Budgets limit what each user can spend. Every one that matches a
	// request has to have room.
	Budgets []Budget `mapstructure:"budgets"`

	// UserLimits is an optional CSV file with limits of single users:
	// a path, or `gs://bucket/object`.
	UserLimits string `mapstructure:"userLimits"`

	// SpendAlerts watch the total of all users.
	SpendAlerts []SpendAlert `mapstructure:"spendAlerts"`

	// Secrets configures the search for secrets in prompts.
	Secrets Secrets `mapstructure:"secrets"`

	// Telemetry says what traces may contain.
	Telemetry Telemetry `mapstructure:"telemetry"`

	// Policies is an optional directory or zip file with Sigil policies, or
	// `gs://bucket/object.zip`.
	Policies string `mapstructure:"policies"`

	// WebSearch runs the web searches of clients where the upstream has none.
	WebSearch WebSearch `mapstructure:"webSearch"`

	// MCP puts MCP servers behind the gateway's sign-in.
	MCP MCP `mapstructure:"mcp"`

	// Shadow says who may send copies of requests to this gateway.
	Shadow Shadow `mapstructure:"shadow"`

	// Aliases map a name clients may use to a model's name.
	Aliases map[string]Alias `mapstructure:"aliases"`

	// Models lists every model on offer. Others don't exist.
	Models []Model `mapstructure:"models"`

	// Clients configures what the gateway tells coding agents.
	Clients Clients `mapstructure:"clients"`
}

// Server configures the HTTP server of the `serve` role.
type Server struct {
	// PublicURL is the address clients use. Requests for other host names
	// are refused when it is set.
	PublicURL string `mapstructure:"publicURL"`

	// Listen is the address to listen on.
	Listen string `mapstructure:"listen"`

	// MaxBodyMiB limits the size of one request body.
	MaxBodyMiB int64 `mapstructure:"maxBodyMiB"`

	// MaxBufferedMiB limits the request bodies a replica holds at once.
	MaxBufferedMiB int64 `mapstructure:"maxBufferedMiB"`

	// MaxConcurrentPerUser limits one user's requests in flight.
	MaxConcurrentPerUser int64 `mapstructure:"maxConcurrentPerUser"`

	// DrainDelay is how long a replica keeps serving after it reported not
	// ready, so that the load balancer notices.
	DrainDelay time.Duration `mapstructure:"drainDelay"`

	// DrainTimeout is how long open streams may take to finish at shutdown.
	DrainTimeout time.Duration `mapstructure:"drainTimeout"`
}

// Worker configures the background jobs of the `worker` role.
type Worker struct {
	// Listen is the address of the worker's health endpoints.
	Listen string `mapstructure:"listen"`

	// ReapInterval is the pause between searches for dead replicas.
	ReapInterval time.Duration `mapstructure:"reapInterval"`

	// ProofInterval is the pause between checks of the upstreams' retention.
	ProofInterval time.Duration `mapstructure:"proofInterval"`
}

// State configures the shared state.
type State struct {
	// Redis is the connection to Redis or Valkey, without cluster mode.
	Redis Redis `mapstructure:"redis"`
}

// Redis configures the connection to Redis or Valkey.
type Redis struct {
	// Address is host:port.
	Address string `mapstructure:"address"`

	// Username is optional.
	Username string `mapstructure:"username"`

	// Password is an optional reference to a secret. `gcp-iam://` signs in
	// to Memorystore with IAM authorization as the platform's identity:
	// the user is `default` unless `username` names another, and no
	// connection is used for longer than half an hour.
	Password string `mapstructure:"password"`

	// TLS turns on encryption. The certificate of Redis is always checked,
	// against the certificate authorities of the system unless `ca` names
	// others.
	TLS bool `mapstructure:"tls"`

	// CA is an optional reference to the certificate authorities that
	// signed the certificate of Redis, as PEM with one or more
	// certificates. A managed Redis has authorities of its own and lists
	// them next to its address. It is read again for new connections, so
	// that a new authority needs no restart. It needs `tls: true`.
	CA string `mapstructure:"ca"`

	// ServerName is the name or IP address the certificate of Redis has to
	// be for, where that isn't the host in `address`. It needs `tls: true`.
	ServerName string `mapstructure:"serverName"`
}

// Auth says whose tokens the gateway accepts.
type Auth struct {
	// Issuers are the accepted OIDC issuers.
	Issuers []Issuer `mapstructure:"issuers"`

	// AdminGroups may change things in the admin API.
	AdminGroups []string `mapstructure:"adminGroups"`

	// ViewerGroups may read everyone's usage.
	ViewerGroups []string `mapstructure:"viewerGroups"`

	// ContentReaders may read the prompts and answers that `store.content`
	// keeps, if they are admins as well. Nobody may while it is empty.
	ContentReaders []string `mapstructure:"contentReaders"`

	// Users says who becomes a user of the gateway.
	Users Users `mapstructure:"users"`

	// Login is the app people use to sign in to the web UI. What it leaves
	// out comes from the first issuer and its first audience.
	Login Login `mapstructure:"login"`

	// CLI is the app that `aigw login` signs in with. The gateway tells it
	// to clients, so that they need nothing but the gateway's address. What
	// it leaves out comes from `login`.
	CLI ClientLogin `mapstructure:"cli"`
}

// Users says who becomes a user of the gateway.
type Users struct {
	// Create is `signIn` or `provisioned`. With `signIn`, the default,
	// everyone with a valid token is a user from their first request. With
	// `provisioned`, only people the identity provider sent by SCIM are, and
	// a valid token of anyone else is refused with the code
	// `account_not_provisioned`. It needs `scim`.
	Create string `mapstructure:"create"`

	// ServiceAccounts get in without being provisioned: applications that
	// sign in with client credentials, and CI jobs. Each is a user ID such
	// as `entra:<object ID>`, the ID without the issuer, or a sign-in name.
	ServiceAccounts []string `mapstructure:"serviceAccounts"`
}

// SCIM is the server an identity provider sends users and groups to, under
// `/scim/v2/` on the address of the `admin` role. It is on when `issuer` is
// set, and then needs at least one of `tokens`, `issuers` and `federation`.
type SCIM struct {
	// Issuer is the name of the issuer in `auth.issuers` whose users arrive
	// by SCIM. A provisioned user and a token of that issuer are the same
	// person when the token's user ID is the SCIM `externalId` or
	// `userName`, or when the sign-in name is the `userName` or the work
	// email.
	Issuer string `mapstructure:"issuer"`

	// Members is `lenient` or `strict`. It says what happens to a member of
	// a group that the identity provider names before it sent the user.
	// `lenient`, the default, keeps the member and makes it a user when the
	// user arrives. `strict` refuses the request.
	Members string `mapstructure:"members"`

	// TrustedProxies is how many addresses your own proxies add to the end
	// of the `X-Forwarded-For` header before a request reaches the gateway.
	// The address in front of them is then taken as the sender of a token
	// request, for the limit and the audit log. With 0, the default, the
	// header is never read and the sender is the address the connection
	// comes from. A number that is too high lets a sender choose its own
	// address, so count what your proxies really add.
	TrustedProxies int `mapstructure:"trustedProxies"`

	// Tokens are references to static bearer tokens, such as
	// `gcp-sm://project/aigw-scim-token`. Two at once let you replace one
	// without a moment in which neither works.
	Tokens []string `mapstructure:"tokens"`

	// Issuers accept signed tokens directly, such as the one Microsoft
	// Entra sends when the secret field of the provisioning app is empty.
	// Without a `userClaim`, the client is named after the `iss` claim.
	Issuers []Issuer `mapstructure:"issuers"`

	// Federation lets the identity provider trade a token it signed for a
	// short-lived token of the gateway, so that neither side keeps a secret.
	Federation Federation `mapstructure:"federation"`
}

// Enabled reports whether the SCIM server is on.
func (scim SCIM) Enabled() bool {
	return scim.Issuer != ""
}

// Federation is workload identity federation for SCIM: the identity
// provider posts a signed token to `/scim/v2/oauth/token` and gets a token
// for the SCIM requests that follow. It is on when `issuer` is set.
type Federation struct {
	// Issuer is the exact `iss` claim of the signed token, such as
	// `https://login.microsoftonline.com/<tenant>/v2.0`.
	Issuer string `mapstructure:"issuer"`

	// JWKSURL is where the signing keys are. Without it, the gateway asks
	// the issuer's discovery document.
	JWKSURL string `mapstructure:"jwksURL"`

	// Audience is the `aud` claim the signed token has to have.
	Audience string `mapstructure:"audience"`

	// AuthorizedParty is the `azp` claim the signed token has to have: the
	// application that asked for it.
	AuthorizedParty string `mapstructure:"authorizedParty"`

	// ClientID is what the identity provider has to send as `client_id`.
	// You choose it and enter it at the identity provider.
	ClientID string `mapstructure:"clientID"`

	// TokenLifetime is how long a token of the gateway works, between one
	// and six hours. The default is one hour.
	TokenLifetime time.Duration `mapstructure:"tokenLifetime"`
}

// ClientLogin is a public app at one of the issuers, for programs on
// people's machines. It has no secret.
type ClientLogin struct {
	// Issuer is the name of the issuer, or its address.
	Issuer string `mapstructure:"issuer"`

	// ClientID identifies the app.
	ClientID string `mapstructure:"clientID"`

	// Scopes are requested at sign-in. Empty asks for `openid`, `email`,
	// `profile` and `offline_access`.
	Scopes []string `mapstructure:"scopes"`

	// Token is the token to send to the gateway: `access`, or `id` for
	// issuers whose access tokens aren't JWTs. Empty means `access`.
	Token string `mapstructure:"token"`
}

// Clients configures what the gateway tells coding agents about itself.
type Clients struct {
	// Gateway is the address to tell programs for requests to models. Empty
	// uses `server.publicURL`.
	Gateway string `mapstructure:"gateway"`

	// Codex configures the model list that Codex reads.
	Codex CodexClient `mapstructure:"codex"`
}

// CodexClient configures the model list that Codex reads.
type CodexClient struct {
	// Catalog is the path of a `models.json` from the Codex release people
	// run. Models found in it keep the settings and instructions OpenAI
	// tuned for them. Without it every model gets Codex's general ones.
	Catalog string `mapstructure:"catalog"`
}

// Login is an app at one of the issuers.
type Login struct {
	// Issuer is the name of the issuer, or its address.
	Issuer string `mapstructure:"issuer"`

	// ClientID identifies the app.
	ClientID string `mapstructure:"clientID"`

	// ClientSecret is an optional reference to a secret. Without one, the
	// app logs in with the platform's identity token.
	ClientSecret string `mapstructure:"clientSecret"`

	// Scopes are requested at sign-in.
	Scopes []string `mapstructure:"scopes"`
}

// Issuer is one OIDC issuer.
type Issuer struct {
	// Name identifies the issuer in user IDs and logs.
	Name string `mapstructure:"name"`

	// Issuer is the exact `iss` claim.
	Issuer string `mapstructure:"issuer"`

	// JWKSURL is where the signing keys are. Without it, the gateway asks
	// the issuer's discovery document.
	JWKSURL string `mapstructure:"jwksURL"`

	// Audiences are the accepted `aud` values. One has to match.
	Audiences []string `mapstructure:"audiences"`

	// UserClaim names the claim that identifies the user for good.
	UserClaim string `mapstructure:"userClaim"`

	// NameClaim names the claim shown to people.
	NameClaim string `mapstructure:"nameClaim"`

	// GroupsClaim names the claim that lists the user's groups.
	GroupsClaim string `mapstructure:"groupsClaim"`

	// Groups are given to every user of this issuer.
	Groups []string `mapstructure:"groups"`

	// Match lists claims that must have exactly this value.
	Match map[string]string `mapstructure:"match"`

	// MaxTokenAge refuses older tokens, whatever their expiry says.
	MaxTokenAge time.Duration `mapstructure:"maxTokenAge"`
}

// Signing is the API signing key of an Oracle Cloud user.
type Signing struct {
	// Tenancy is the OCID of the tenancy.
	Tenancy string `mapstructure:"tenancy"`

	// User is the OCID of the user the key belongs to.
	User string `mapstructure:"user"`

	// Fingerprint is what the console shows for the key, such as
	// `12:34:56:...`.
	Fingerprint string `mapstructure:"fingerprint"`

	// PrivateKey is a reference to the key in PEM format, such as
	// `gcp-sm://project/aigw-oci-key`.
	PrivateKey string `mapstructure:"privateKey"`
}

// Set reports whether any of it is configured.
func (signing Signing) Set() bool { return signing != Signing{} }

// Upstream is a place models run.
type Upstream struct {
	// Type is the kind of provider.
	Type UpstreamType `mapstructure:"type"`

	// BaseURL replaces the provider's public address.
	BaseURL string `mapstructure:"baseURL"`

	// APIKey is a reference to a secret, such as `env://ANTHROPIC_API_KEY`.
	APIKey string `mapstructure:"apiKey"`

	// Region is the cloud region, for Bedrock and Oracle.
	Region string `mapstructure:"region"`

	// Role is the AWS role to take on. Empty uses the developer's own
	// short-lived login.
	Role string `mapstructure:"role"`

	// ProfileScope chooses inference profiles on Bedrock: `global`, `us`,
	// `eu` or empty for none.
	ProfileScope string `mapstructure:"profileScope"`

	// Resource is the name of the resource on Foundry.
	Resource string `mapstructure:"resource"`

	// Subscription and ResourceGroup locate the resource on Azure. They are
	// needed to list its deployments and to prove its retention.
	Subscription string `mapstructure:"subscription"`

	// ResourceGroup is the Azure resource group.
	ResourceGroup string `mapstructure:"resourceGroup"`

	// TenantID and ClientID are the Entra app the gateway logs in with.
	// Empty uses the developer's own short-lived login.
	TenantID string `mapstructure:"tenantID"`

	// ClientID is the Entra app's ID, or Anthropic's service account.
	ClientID string `mapstructure:"clientID"`

	// Workspace is the Anthropic workspace, to prove its retention.
	Workspace string `mapstructure:"workspace"`

	// Compartment is the Oracle Cloud compartment.
	Compartment string `mapstructure:"compartment"`

	// Project is the OCID of the Generative AI project on Oracle Cloud.
	Project string `mapstructure:"project"`

	// Signing signs requests to Oracle Cloud with the API key of a user,
	// instead of `apiKey`.
	Signing Signing `mapstructure:"signing"`

	// Quota turns on routing by quota.
	Quota Quota `mapstructure:"quota"`

	// DropParams lists parameters the provider rejects.
	DropParams []DropRule `mapstructure:"dropParams"`

	// Failover can be `off`, so that errors of this upstream go straight to
	// the client.
	Failover string `mapstructure:"failover"`

	// Betas says where the upstream reads the betas of Anthropic's API that
	// a client asks for: `header` for the header `Anthropic-Beta`, `body`
	// for the field `anthropic_beta`. Empty follows the type: `body` for
	// Bedrock's runtime endpoint, `header` everywhere else.
	Betas string `mapstructure:"betas"`

	// Discount is a negotiated rate, for every model.
	Discount Percent `mapstructure:"discount"`

	// ProofExpires is when the provider's approval ends, such as
	// `2027-06-30`. The gateway warns 90 days before.
	ProofExpires string `mapstructure:"proofExpires"`

	// Residency is where the upstream processes data, such as `global`.
	Residency string `mapstructure:"residency"`

	// PromptCache says what the gateway does for the provider's prompt
	// cache at this upstream.
	PromptCache PromptCache `mapstructure:"promptCache"`

	// FirstByteTimeout bounds the wait for the response headers.
	FirstByteTimeout time.Duration `mapstructure:"firstByteTimeout"`

	// IdleTimeout bounds the silence within a response.
	IdleTimeout time.Duration `mapstructure:"idleTimeout"`

	// Models lists the models this upstream can run.
	Models []UpstreamModel `mapstructure:"models"`
}

// UpstreamModel is a model at an upstream.
type UpstreamModel struct {
	// Model is the name clients use.
	Model string `mapstructure:"model"`

	// ID is the string the provider receives. It defaults to Model.
	ID string `mapstructure:"id"`

	// Endpoint forces `runtime` or `mantle` on Bedrock.
	Endpoint string `mapstructure:"endpoint"`

	// Formats are the API formats the model has here. Empty uses what is
	// known about the provider.
	Formats []string `mapstructure:"formats"`

	// ReasoningBoundary names a group of upstreams that can read each
	// other's encrypted reasoning.
	ReasoningBoundary string `mapstructure:"reasoningBoundary"`

	// Price is what the provider charges. Missing rates come from the lock
	// file.
	Price Price `mapstructure:"price"`

	// Quota overrides the provider's value.
	Quota ModelQuota `mapstructure:"quota"`

	// Limits override the provider's values.
	Limits Limits `mapstructure:"limits"`

	// Capabilities override what is known about the provider.
	Capabilities Capabilities `mapstructure:"capabilities"`

	// PromptCache overrides the upstream's setting for this model.
	PromptCache PromptCache `mapstructure:"promptCache"`

	// Retires is the date the provider announced. It comes from the lock
	// file only.
	Retires string `mapstructure:"-"`
}

// Limits are the sizes a model can handle.
type Limits struct {
	// ContextWindow is the most tokens of input and output together.
	ContextWindow int64 `mapstructure:"contextWindow" yaml:"contextWindow,omitempty"`

	// MaxOutput is the most tokens of output.
	MaxOutput int64 `mapstructure:"maxOutput" yaml:"maxOutput,omitempty"`
}

// Where an upstream reads the betas of Anthropic's API.
const (
	// BetasHeader is the header `Anthropic-Beta`.
	BetasHeader = "header"

	// BetasBody is the field `anthropic_beta` in the body.
	BetasBody = "body"
)

// PromptCache says what the gateway does for the provider's prompt cache.
type PromptCache struct {
	// Inject adds cache markers to requests in Anthropic's Messages format
	// that set none: on the last tool, on the system prompt and on the
	// last two user turns. It is off unless it is `true`. A client that
	// sets its own markers is left alone.
	//
	// Turning it on or off changes the bytes the provider sees, so the
	// first requests after the change find nothing in the cache.
	Inject *bool `mapstructure:"inject" yaml:"inject,omitempty"`
}

// Capabilities are features a model has at an upstream.
type Capabilities struct {
	// WebSearch is set when the provider runs the web search tool itself.
	WebSearch *bool `mapstructure:"webSearch" yaml:"webSearch,omitempty"`

	// Vision, PDF and Tools say whether the model reads images, reads PDF
	// files and calls tools. The gateway doesn't act on them: they are for
	// the model lists that client tools read. Empty uses what is known
	// about the model, and says nothing in the lists when nothing is.
	Vision *bool `mapstructure:"vision" yaml:"vision,omitempty"`

	// PDF says whether the model reads PDF files, for the model lists.
	PDF *bool `mapstructure:"pdf" yaml:"pdf,omitempty"`

	// Tools says whether the model calls tools, for the model lists.
	Tools *bool `mapstructure:"tools" yaml:"tools,omitempty"`

	// Reasoning says whether the model takes a reasoning effort. With
	// `false` the gateway leaves the effort out of requests to it instead
	// of letting the provider refuse them. Empty uses what is known about
	// the model, and sends the effort on when nothing is.
	Reasoning *bool `mapstructure:"reasoning" yaml:"reasoning,omitempty"`
}

// Quota turns on routing by quota for an upstream.
type Quota struct {
	// Source is `auto` to follow the provider's numbers. Empty turns
	// routing by quota off.
	Source string `mapstructure:"source"`

	// NewSessionsUntil is how full a pool may be for new sessions.
	NewSessionsUntil Percent `mapstructure:"newSessionsUntil"`

	// RunningSessionsUntil is how full a pool may be for running sessions.
	RunningSessionsUntil Percent `mapstructure:"runningSessionsUntil"`

	// Counting is how the provider counts: `bedrock` or `foundry`. Empty
	// follows the upstream's type.
	Counting string `mapstructure:"counting"`
}

// ModelQuota is the quota of one model at an upstream.
type ModelQuota struct {
	// TokensPerMinute is the size of the pool.
	TokensPerMinute int64 `mapstructure:"tokensPerMinute" yaml:"tokensPerMinute,omitempty"`

	// OutputWeight is how many tokens of quota one token of output uses.
	OutputWeight int64 `mapstructure:"outputWeight" yaml:"outputWeight,omitempty"`
}

// DropRule removes parameters a provider rejects.
type DropRule struct {
	// Params are names of top-level fields, or paths into them such as
	// `reasoning.effort`.
	Params []string `mapstructure:"params"`

	// Models limits the rule to these patterns.
	Models []string `mapstructure:"models"`

	// Clients limits the rule to these client programs.
	Clients []string `mapstructure:"clients"`
}

// Percent is a share between 0 and 100, written as `80%`.
type Percent float64

// Rates are US dollars per million tokens.
type Rates struct {
	// Input is the price of new input.
	Input *float64 `mapstructure:"input" yaml:"input,omitempty"`

	// Output is the price of output, reasoning included.
	Output *float64 `mapstructure:"output" yaml:"output,omitempty"`

	// CacheRead is the price of input read from the cache.
	CacheRead *float64 `mapstructure:"cacheRead" yaml:"cacheRead,omitempty"`

	// CacheWrite is the price of input written to the five minute cache.
	CacheWrite *float64 `mapstructure:"cacheWrite" yaml:"cacheWrite,omitempty"`

	// CacheWrite1h is the price of input written to the one hour cache.
	CacheWrite1h *float64 `mapstructure:"cacheWrite1h" yaml:"cacheWrite1h,omitempty"`
}

// Price is what a provider charges for a model.
type Price struct {
	Rates `mapstructure:",squash" yaml:",inline"`

	// Free is set by writing `price: free`. It is the only way to run a
	// model without a price.
	Free bool `mapstructure:"-" yaml:"free,omitempty"`

	// Tiers replace the rates of requests with a long input.
	Tiers []Tier `mapstructure:"tiers" yaml:"tiers,omitempty"`
}

// Tier holds the rates above an input size.
type Tier struct {
	Rates `mapstructure:",squash" yaml:",inline"`

	// AboveInputTokens is the input size the tier starts after.
	AboveInputTokens int64 `mapstructure:"aboveInputTokens" yaml:"aboveInputTokens"`
}

// Route picks the upstreams of a model.
type Route struct {
	// Models are patterns of model names.
	Models []string `mapstructure:"models"`

	// Groups limits the route to people in one of these groups.
	Groups []string `mapstructure:"groups"`

	// Upstreams are in order of preference.
	Upstreams []string `mapstructure:"upstreams"`
}

// DataPolicy restricts where data may go.
type DataPolicy struct {
	// Models limits the rule to these patterns. Empty means every model.
	Models []string `mapstructure:"models"`

	// Groups limits the rule to people in one of these groups.
	Groups []string `mapstructure:"groups"`

	// Retention is the most a provider may keep: `none`, `efs` or `any`.
	Retention string `mapstructure:"retention"`

	// Residency is where data has to stay, such as `eu`.
	Residency string `mapstructure:"residency"`

	// Allow names request fields and tool types that you have checked to
	// work with zero data retention, in addition to the ones the gateway
	// knows. Patterns such as `web_search_*` work. With it, a new feature
	// of a provider needs a line of configuration and no new release.
	Allow []string `mapstructure:"allow"`
}

// ModelAccess decides who may use which model groups.
type ModelAccess struct {
	// Restricted groups are only open to people granted them by name.
	Restricted []string `mapstructure:"restricted"`

	// Default applies to people no grant matches.
	Default []string `mapstructure:"default"`

	// Grants add up.
	Grants []Grant `mapstructure:"grants"`
}

// Grant gives a group of people some model groups.
type Grant struct {
	// Group is a group from the user's token.
	Group string `mapstructure:"group"`

	// User is a user's ID or sign-in name, instead of a group.
	User string `mapstructure:"user"`

	// Models are names of model groups.
	Models []string `mapstructure:"models"`
}

// Model is a model on offer.
type Model struct {
	// Name is what clients send.
	Name string `mapstructure:"name"`

	// DisplayName is what people see.
	DisplayName string `mapstructure:"displayName"`

	// Description says in a sentence what the model is good for. The model
	// hub shows it.
	Description string `mapstructure:"description"`

	// Vendor is who made the model, such as `Anthropic`. Empty guesses it
	// from the name.
	Vendor string `mapstructure:"vendor"`

	// DefaultMaxOutput is used when a translated request has no limit and
	// the provider requires one.
	DefaultMaxOutput int64 `mapstructure:"defaultMaxOutput"`

	// Auto makes this a name that stands for one of several models.
	Auto *AutoModel `mapstructure:"auto"`

	// Metadata is for tools that read the model list. The gateway ignores it.
	Metadata map[string]any `mapstructure:"metadata"`
}

// Alias is another name for a model. In the file it is the model's name,
// as in `opus: claude-opus-5-5`, or a block with `model` and what the model
// lists show for the alias.
//
// An alias with a display name or metadata is listed like a model, marked
// as an alias. One without is only a name that works.
type Alias struct {
	// Model is the name of the model it stands for.
	Model string `mapstructure:"model"`

	// DisplayName is what people see in a list.
	DisplayName string `mapstructure:"displayName"`

	// Metadata is for tools that read the model list. The gateway ignores it.
	Metadata map[string]any `mapstructure:"metadata"`
}

// Listed says whether the model lists show the alias as an entry of its own.
func (alias Alias) Listed() bool {
	return alias.DisplayName != "" || len(alias.Metadata) > 0
}

// AutoModel picks a real model once per session. The first rule that matches
// wins.
type AutoModel struct {
	// Rules are tried in order.
	Rules []AutoRule `mapstructure:"rules"`

	// Default is the model when no rule matches.
	Default string `mapstructure:"default"`
}

// AutoRule picks a model by simple facts of the session's first request.
type AutoRule struct {
	// Model is the real model.
	Model string `mapstructure:"model"`

	// MaxPromptBytes matches requests up to this size. 0 matches any.
	MaxPromptBytes int64 `mapstructure:"maxPromptBytes"`

	// Tools matches requests with tools if true, without if false.
	Tools *bool `mapstructure:"tools"`

	// Effort matches requests that ask for one of these efforts, such as
	// `[high, xhigh, max]`. Empty matches any.
	Effort []string `mapstructure:"effort"`
}

// Admin configures the `admin` role.
type Admin struct {
	// Listen is the address to listen on.
	Listen string `mapstructure:"listen"`

	// PublicURL is the address people open, needed for the sign-in. Empty
	// uses the address of the gateway, for one address behind a proxy.
	PublicURL string `mapstructure:"publicURL"`

	// Support is whom people ask for help. The web UI links to it where it
	// tells somebody that a budget is used up or a model isn't theirs.
	Support Support `mapstructure:"support"`
}

// Support is whom people ask for help.
type Support struct {
	// Name is what the link says, such as a team or a chat channel.
	Name string `mapstructure:"name"`

	// URL is where it leads: an `https://` page or a `mailto:` address.
	URL string `mapstructure:"url"`
}

// Store configures the database.
type Store struct {
	// Postgres is the connection to Postgres.
	Postgres Postgres `mapstructure:"postgres"`

	// KeepEvents is how long single usage events are kept.
	KeepEvents time.Duration `mapstructure:"keepEvents"`

	// KeepRefusals is how long the gateway keeps why it refused a request
	// before it started. It has to be above zero.
	KeepRefusals time.Duration `mapstructure:"keepRefusals"`

	// Content says whether the gateway keeps prompts and answers in
	// Postgres: `none`, `redacted` or `full`. It is `none` unless someone
	// turns it on, and then every request and its answer is readable by the
	// people in `auth.contentReaders` until `keepContent` has passed. A
	// provider that keeps nothing changes nothing about this copy.
	Content string `mapstructure:"content"`

	// KeepContent is how long stored content is kept.
	KeepContent time.Duration `mapstructure:"keepContent"`

	// MaxContentBytes is how much of each body is kept: the request, the
	// request as the provider got it, and the answer. What is longer is cut
	// and marked.
	MaxContentBytes int `mapstructure:"maxContentBytes"`
}

// StoresContent reports whether prompts and answers are kept.
func (store Store) StoresContent() bool {
	return store.Content == ContentRedacted || store.Content == ContentFull
}

// Postgres configures the connection to Postgres.
type Postgres struct {
	// Address is host:port, or `/cloudsql/project:region:instance`.
	Address string `mapstructure:"address"`

	// Database is the name of the database.
	Database string `mapstructure:"database"`

	// Username is the login.
	Username string `mapstructure:"username"`

	// Password is a reference to a secret. `gcp-iam://` uses the platform's
	// identity instead.
	Password string `mapstructure:"password"`

	// TLS is `disable`, `require`, `verify-ca` or `verify-full`. Only the
	// last two check who answers: `verify-ca` that a known certificate
	// authority signed the server's certificate, `verify-full` also that
	// the certificate is for the server's name.
	TLS string `mapstructure:"tls"`

	// CA is an optional reference to the certificate authorities that
	// signed the certificate of Postgres, as PEM with one or more
	// certificates. A managed Postgres has authorities of its own and
	// offers them as a file. It is read again for new connections, so that
	// a new authority needs no restart. It needs `tls: verify-ca` or
	// `tls: verify-full`. Without it the authorities of the system decide.
	CA string `mapstructure:"ca"`

	// ServerName is the name the certificate of Postgres has to be for
	// under `verify-full`, where that isn't the host in `address`.
	ServerName string `mapstructure:"serverName"`

	// Owner is the database role that owns the tables, if each role of the
	// gateway has its own login. `aigw migrate` creates it.
	Owner string `mapstructure:"owner"`

	// Members are the logins that act as the owner. `aigw migrate` grants
	// them the role.
	Members []string `mapstructure:"members"`

	// Migrate says who brings the tables up to date. With `job`, which is
	// the default, only `aigw migrate` does, and the other roles refuse to
	// start on tables that are too old. With `auto`, the admin and worker
	// roles do it themselves when they start.
	Migrate MigrateMode `mapstructure:"migrate"`
}

// MigrateMode says who brings the tables of the database up to date.
type MigrateMode string

const (
	// MigrateJob leaves it to `aigw migrate`.
	MigrateJob MigrateMode = "job"

	// MigrateAuto lets the admin and worker roles do it when they start.
	MigrateAuto MigrateMode = "auto"
)

// Failover says when a request moves to the next upstream.
type Failover struct {
	// Retries are extra attempts at the same upstream, by kind of error.
	Retries FailureCounts `mapstructure:"retries"`

	// OpenAfter is how many errors in a row take an upstream out, by kind.
	OpenAfter FailureCounts `mapstructure:"openAfter"`

	// OpenFor is how long it stays out.
	OpenFor time.Duration `mapstructure:"openFor"`

	// Timeout bounds the wait for the first byte, where the upstream sets
	// no other.
	Timeout time.Duration `mapstructure:"timeout"`

	// EncryptedAgentMessages keeps the messages between Codex's agents
	// encrypted for models other than GPT, whose messages always are. A
	// session can then only move to another provider with a gap in its
	// history.
	EncryptedAgentMessages bool `mapstructure:"encryptedAgentMessages"`
}

// FailureCounts holds a number per kind of error.
type FailureCounts struct {
	// RateLimit counts status 429.
	RateLimit int64 `mapstructure:"rateLimit"`

	// ServerError counts status 5xx and broken connections.
	ServerError int64 `mapstructure:"serverError"`

	// Timeout counts calls without a first byte in time.
	Timeout int64 `mapstructure:"timeout"`

	// Auth counts refused logins.
	Auth int64 `mapstructure:"auth"`
}

// Sealing holds the keys for encrypted content.
type Sealing struct {
	// Active is the ID of the key for new content.
	Active string `mapstructure:"active"`

	// Keys can all be read. Keep an old one for 90 days after it was last
	// active: losing a key loses compacted conversations.
	Keys []SealingKey `mapstructure:"keys"`
}

// SealingKey is one key.
type SealingKey struct {
	// ID names the key inside the sealed content.
	ID string `mapstructure:"id"`

	// Secret is a reference to 32 random bytes in base64.
	Secret string `mapstructure:"secret"`

	// KMSKey is set when the secret is encrypted with this Cloud KMS key.
	KMSKey string `mapstructure:"kmsKey"`
}

// Budget limits what each user can spend.
type Budget struct {
	// Name identifies the budget in errors, reports and the limits file.
	Name string `mapstructure:"name"`

	// Models is a model group. Empty counts every model.
	Models string `mapstructure:"models"`

	// Window says when the budget starts over.
	Window Window `mapstructure:"window"`

	// Default is the limit of everyone without another one. Without it, the
	// budget applies only to the users and groups it lists.
	Default *Limit `mapstructure:"default"`

	// Limits are for groups and single users.
	Limits []BudgetLimit `mapstructure:"limits"`
}

// Limit is an amount of US dollars, or `unlimited`.
type Limit struct {
	// Dollars is the amount.
	Dollars float64

	// Unlimited switches the budget off.
	Unlimited bool
}

// WindowType is the kind of a budget's window.
type WindowType string

// The kinds of window.
const (
	// WindowFixed follows the calendar.
	WindowFixed WindowType = "fixed"

	// WindowSession opens with the user's first request.
	WindowSession WindowType = "session"
)

// Window says when a budget starts over.
type Window struct {
	// Type is `fixed` or `session`.
	Type WindowType `mapstructure:"type"`

	// Every is `hour`, `day`, `week` or `month`, for fixed windows.
	Every string `mapstructure:"every"`

	// Start is the weekday a week starts on.
	Start string `mapstructure:"start"`

	// Timezone is an IANA name.
	Timezone string `mapstructure:"timezone"`

	// Duration is the length of a session window.
	Duration time.Duration `mapstructure:"duration"`
}

// BudgetLimit is the limit of a group or a user.
type BudgetLimit struct {
	// Group is a group from the user's token.
	Group string `mapstructure:"group"`

	// User is a user's ID or sign-in name.
	User string `mapstructure:"user"`

	// Limit is the amount.
	Limit Limit `mapstructure:"limit"`
}

// SpendAlert watches the total of all users.
type SpendAlert struct {
	// Every is `day`, `week` or `month`.
	Every string `mapstructure:"every"`

	// WarnAt is in US dollars.
	WarnAt float64 `mapstructure:"warnAt"`

	// AlertAt is in US dollars.
	AlertAt float64 `mapstructure:"alertAt"`
}

// The modes for secrets in prompts.
const (
	// SecretsOff doesn't search.
	SecretsOff = "off"

	// SecretsFlag reports secrets and changes nothing.
	SecretsFlag = "flag"

	// SecretsEnforce does what the policy decides.
	SecretsEnforce = "enforce"
)

// Secrets configures the search for secrets in prompts.
type Secrets struct {
	// Mode is `off`, `flag` or `enforce`.
	Mode string `mapstructure:"mode"`

	// Disable lists detectors that stay off.
	Disable []string `mapstructure:"disable"`
}

// The kinds of content in traces.
const (
	// ContentNone keeps prompts and responses out.
	ContentNone = "none"

	// ContentRedacted removes secrets and personal data first.
	ContentRedacted = "redacted"

	// ContentFull records everything.
	ContentFull = "full"
)

// Telemetry says what traces may contain.
type Telemetry struct {
	// Content is `none`, `redacted` or `full`.
	Content string `mapstructure:"content"`
}

// WebSearch runs the web searches of clients where the upstream has none.
type WebSearch struct {
	// Provider is `agentcore`, `mock` or empty for none.
	Provider string `mapstructure:"provider"`

	// Gateway is the address of the AgentCore gateway, or of the mock.
	Gateway string `mapstructure:"gateway"`

	// Region is the AWS region of the AgentCore gateway.
	Region string `mapstructure:"region"`

	// Role is the AWS role to take on.
	Role string `mapstructure:"role"`

	// PricePerThousand is in US dollars.
	PricePerThousand float64 `mapstructure:"pricePerThousand"`

	// MaxUses bounds the searches of one request.
	MaxUses int `mapstructure:"maxUses"`

	// Retention is what the search service keeps: `none` or `any`. With
	// `any`, it is off for requests that need `none`.
	Retention string `mapstructure:"retention"`
}

// The ways the gateway signs in to an MCP server.
const (
	// MCPAuthNone sends no credential.
	MCPAuthNone = "none"

	// MCPAuthService sends one credential for everyone.
	MCPAuthService = "service"

	// MCPAuthUser sends the token the server gave to the person who calls,
	// which the gateway keeps for them.
	MCPAuthUser = "user"

	// MCPAuthSigned sends a short token the gateway signs, which names
	// the person who calls.
	MCPAuthSigned = "signed"

	// MCPAuthExchange sends a token the gateway gets for the person from
	// an authorization server, in exchange for the token they came with.
	MCPAuthExchange = "exchange"
)

// The ways to trade a person's token for one a server accepts.
const (
	// MCPFlowTokenExchange is OAuth 2.0 Token Exchange, RFC 8693. It is
	// the default.
	MCPFlowTokenExchange = "token-exchange"

	// MCPFlowOnBehalfOf is the on-behalf-of flow of Microsoft Entra ID.
	MCPFlowOnBehalfOf = "on-behalf-of"
)

// What people get of an MCP server's tools.
const (
	// MCPToolsPinned offers the tools an administrator approved, in the
	// form they were approved in. It is the default.
	MCPToolsPinned = "pinned"

	// MCPToolsOpen passes on whatever the server lists.
	MCPToolsOpen = "open"
)

// MCPTransportHTTP is Streamable HTTP, of any revision.
const MCPTransportHTTP = "http"

// MCPTransportSSE is the older transport, "HTTP with SSE" of revision
// 2024-11-05: one stream that stays open, and messages posted beside it.
const MCPTransportSSE = "sse"

// MCP puts MCP servers behind the gateway's sign-in. A client reaches the
// server `github` at `<gateway>/mcp/github`.
type MCP struct {
	// CallsPerMinute is how many tools of one server one person may call
	// within a minute, for servers that don't say. 0 is no limit.
	CallsPerMinute int `mapstructure:"callsPerMinute"`

	// KeepCalls is how long the gateway keeps the record of a call of a
	// tool: who called what, and what the gateway decided. It holds no
	// arguments and no results. 90 days by default.
	KeepCalls time.Duration `mapstructure:"keepCalls"`

	// Servers are the MCP servers on offer, by their key. A key has at
	// most 16 characters of `a-z`, `0-9` and `-`: clients put it in front
	// of every tool name, and some allow 60 characters for both.
	Servers map[string]MCPServer `mapstructure:"servers"`

	// Groups name sets of servers, as patterns of their keys.
	Groups map[string][]string `mapstructure:"groups"`

	// Vault holds the keys that seal what servers hand out for people:
	// their tokens. It is needed as soon as a server has `auth: user`,
	// and is a keyset of its own, so that reading stored prompts and
	// using somebody's sign-in are two different secrets.
	Vault Sealing `mapstructure:"vault"`

	// Access decides who may use which groups of servers. Without any
	// group, everyone who can sign in may use every server.
	Access MCPAccess `mapstructure:"access"`

	// Clients lets programs sign in with OAuth that can't get a token
	// from `aigw`, such as Cursor, VS Code and Gemini CLI.
	Clients MCPClients `mapstructure:"clients"`

	// Registry is how the servers are listed for clients that read an
	// MCP registry, at `<gateway>/v0.1/servers`.
	Registry MCPRegistry `mapstructure:"registry"`
}

// MCPListedPublic is the value of `listed` that shows a server to callers
// who are not signed in.
const MCPListedPublic = "public"

// MCPRegistry is the list of the servers in the format of the MCP
// registry. A caller who is signed in gets the servers they may use.
type MCPRegistry struct {
	// Anonymous also answers callers who are not signed in, with the
	// servers that have `listed: public`. GitHub Copilot reads a registry
	// that way. Whoever can reach the gateway then learns the names,
	// titles and descriptions of those servers.
	Anonymous bool `mapstructure:"anonymous"`
}

// MCPClients makes the gateway the authorization server of its own MCP
// endpoints. A program sends the person to the web UI, where they sign
// in as for everything else and say yes to that program for one MCP
// server. The program gets a token of the gateway for that server alone.
type MCPClients struct {
	// SignIn turns it on. Without it, MCP takes the tokens of the
	// identity provider only, which `aigw` hands to a program.
	SignIn bool `mapstructure:"signIn"`

	// Keep is how long a person's yes lasts before a program has to ask
	// again. Empty means 30 days where an identity provider sends its
	// users by SCIM, and 12 hours where it doesn't: without SCIM the
	// gateway only learns at a sign-in that somebody left or changed
	// groups.
	Keep time.Duration `mapstructure:"keep"`

	// Documents lets a program name itself by the address of a document
	// that describes it, which the gateway fetches. On unless set to
	// false.
	Documents *bool `mapstructure:"documents"`

	// Known are the programs an administrator entered, for those that
	// neither publish such a document nor register themselves.
	Known []MCPClient `mapstructure:"known"`

	// Registration lets programs register themselves.
	Registration MCPRegistration `mapstructure:"registration"`
}

// UsesDocuments reports whether a program may name itself by the address
// of a metadata document.
func (clients MCPClients) UsesDocuments() bool {
	return clients.Documents == nil || *clients.Documents
}

// MCPClient is a program an administrator entered.
type MCPClient struct {
	// ID is what the program sends as `client_id`.
	ID string `mapstructure:"id"`

	// Name is what people read on the consent page.
	Name string `mapstructure:"name"`

	// Redirects are the addresses a browser may be sent back to, as the
	// program sends them. The port of an address on the person's own
	// computer doesn't count.
	Redirects []string `mapstructure:"redirects"`
}

// MCPRegistration lets programs register themselves, which Gemini CLI
// and older clients need. A program that registers itself can only be
// sent back to the person's own computer, or to one of Redirects.
type MCPRegistration struct {
	// Enabled turns it on.
	Enabled bool `mapstructure:"enabled"`

	// Redirects are addresses besides the person's own computer that a
	// program may register, such as the scheme of a desktop app.
	Redirects []string `mapstructure:"redirects"`
}

// MCPServer is one MCP server behind the gateway.
type MCPServer struct {
	// URL is the server's MCP address.
	URL string `mapstructure:"url"`

	// Transport is `http` for Streamable HTTP, which is what a server
	// speaks unless it is old, and `sse` for the transport before it,
	// where `url` is the address of the stream.
	Transport string `mapstructure:"transport"`

	// Title is what people see instead of the key.
	Title string `mapstructure:"title"`

	// Description says in a sentence what the server is for.
	Description string `mapstructure:"description"`

	// Auth is how the gateway signs in to the server: `none`, the default,
	// `service` for one credential that everyone shares, `user` for each
	// person's own sign-in at the server, `signed` for a short token the
	// gateway signs that names the person, or `exchange` for a token an
	// authorization server gives in exchange for the person's own.
	Auth string `mapstructure:"auth"`

	// Signed says what the gateway's token says, for `auth: signed`.
	Signed MCPSigned `mapstructure:"signed"`

	// Exchange says where and how the person's token is exchanged, for
	// `auth: exchange`.
	Exchange MCPExchange `mapstructure:"exchange"`

	// OAuth says how people sign in at the server, for `auth: user`.
	OAuth MCPOAuth `mapstructure:"oauth"`

	// Credential is a reference to the secret for `auth: service`, such
	// as `gcp-sm://mcp-docs`.
	Credential string `mapstructure:"credential"`

	// Header is the header the credential goes into. `Authorization`, the
	// default, gets it as a bearer token, and any other gets it as it is.
	Header string `mapstructure:"header"`

	// Tools says what people get of the server's tools. With `pinned`,
	// the default, they get the tools an administrator approved, as they
	// were when they were approved: a description the server changes
	// later reaches nobody until somebody has read the change. With
	// `open` they get whatever the server lists at the moment.
	Tools string `mapstructure:"tools"`

	// Listed is `public` to show the server in the registry to callers
	// who are not signed in, which also needs `mcp.registry.anonymous`.
	// Using the server needs a sign-in either way.
	Listed string `mapstructure:"listed"`

	// Private allows an address inside a private network. Without it the
	// gateway refuses to call private, loopback and link-local addresses,
	// so that a server's address can't point it at its own network.
	Private bool `mapstructure:"private"`

	// Timeout bounds one call. Empty means five minutes.
	Timeout time.Duration `mapstructure:"timeout"`

	// CallsPerMinute is how many tools of this server one person may
	// call within a minute. Nil takes `mcp.callsPerMinute`, and 0 is no
	// limit.
	CallsPerMinute *int `mapstructure:"callsPerMinute"`
}

// PinsTools reports whether people only get the tools of the server that
// an administrator approved.
func (server MCPServer) PinsTools() bool {
	return server.Tools != MCPToolsOpen
}

// MCPOAuth is how the gateway asks an MCP server's authorization server
// for a person's consent. Everything in it is optional: without a client
// ID the gateway registers itself, and without a metadata address it finds
// the authorization server the way the protocol describes.
type MCPOAuth struct {
	// ClientID is the client an administrator registered for the gateway
	// at the authorization server. Its redirect address is the gateway's
	// own, `/auth/mcp/callback` at the address of the dashboard.
	ClientID string `mapstructure:"clientId"`

	// ClientSecret is a reference to that client's secret, such as
	// `gcp-sm://mcp-github`. Empty for a public client.
	ClientSecret string `mapstructure:"clientSecret"`

	// Scopes are the permissions to ask for. Empty asks for what the
	// server names.
	Scopes []string `mapstructure:"scopes"`

	// MetadataURL is the authorization server's metadata document, for a
	// server that doesn't say where it is. Both the OAuth and the OpenID
	// Connect document work.
	MetadataURL string `mapstructure:"metadataUrl"`

	// Resource is what the gateway names as the resource it wants a token
	// for. Empty names the server's address, and `none` leaves it out,
	// which authorization servers such as Entra ID need.
	Resource string `mapstructure:"resource"`
}

// MCPSigned is what the token says that the gateway signs for a server.
// The server checks it against the gateway's keys at
// `/.well-known/jwks.json`, with the gateway's address as the issuer.
type MCPSigned struct {
	// Audience is the token's audience. Empty names the server's `url`.
	Audience string `mapstructure:"audience"`

	// Groups adds the person's groups to the token, as `groups`.
	Groups bool `mapstructure:"groups"`
}

// MCPExchange is how the gateway trades the token a person came with for
// one an MCP server accepts. The person is not asked.
type MCPExchange struct {
	// TokenURL is the token endpoint of the authorization server.
	TokenURL string `mapstructure:"tokenUrl"`

	// Flow is `token-exchange` for RFC 8693, the default, or
	// `on-behalf-of` for Microsoft Entra ID.
	Flow string `mapstructure:"flow"`

	// ClientID is the client the gateway is at the authorization server.
	ClientID string `mapstructure:"clientId"`

	// ClientAssertion is a reference to a token that proves the gateway
	// is that client, without a secret: `gcp-id://api://AzureADTokenExchange`
	// is the gateway's Google identity for an Entra app that trusts it.
	ClientAssertion string `mapstructure:"clientAssertion"`

	// ClientSecret is a reference to the client's secret, such as
	// `gcp-sm://mcp-exchange`, for an authorization server that takes
	// nothing else.
	ClientSecret string `mapstructure:"clientSecret"`

	// Scope is what the new token is for, such as `api://wiki/.default`.
	Scope string `mapstructure:"scope"`

	// Audience names the server the token is for, in a token exchange.
	// Entra takes a scope instead.
	Audience string `mapstructure:"audience"`

	// Resource is the address of the server the token is for, for an
	// authorization server that wants it in place of an audience.
	Resource string `mapstructure:"resource"`
}

// MCPResourceNone leaves the resource out of the sign-in at a server.
const MCPResourceNone = "none"

// MCPAccess decides who may use which groups of servers.
type MCPAccess struct {
	// Restricted groups are only open to people granted them by name.
	Restricted []string `mapstructure:"restricted"`

	// Default applies to people no grant matches.
	Default []string `mapstructure:"default"`

	// Grants add up.
	Grants []MCPGrant `mapstructure:"grants"`
}

// MCPGrant gives a group of people some groups of servers.
type MCPGrant struct {
	// Group is a group from the user's token.
	Group string `mapstructure:"group"`

	// User is a user's ID or sign-in name, instead of a group.
	User string `mapstructure:"user"`

	// Servers are names of server groups.
	Servers []string `mapstructure:"servers"`
}

// Shadow says who may send copies of requests.
type Shadow struct {
	// Senders are the user IDs of the gateways that may, as `issuer:user`.
	Senders []string `mapstructure:"senders"`

	// Candidates are the addresses copies can be sent to, by tag.
	Candidates map[string]string `mapstructure:"candidates"`

	// Credential is a reference to the token that proves where a copy comes
	// from. Without one, it is the identity token of the Google service
	// account.
	Credential string `mapstructure:"credential"`
}

// CallLimits returns how many tools of each server one person may call
// within a minute. A server without a limit is not in it.
func (mcp MCP) CallLimits() map[string]int {
	limits := map[string]int{}

	for key, server := range mcp.Servers {
		limit := mcp.CallsPerMinute
		if server.CallsPerMinute != nil {
			limit = *server.CallsPerMinute
		}

		if limit > 0 {
			limits[key] = limit
		}
	}

	return limits
}
