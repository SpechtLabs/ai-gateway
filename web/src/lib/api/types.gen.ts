// Written by scripts/gen-types.ts from api/v1alpha1. Don't edit it.
// Run `mise run web:types` after a change to the Go types.

/** Me is the person who is signed in. */
export interface Me {
  /** User is the ID. */
  user: string;
  /** Name is for display. */
  name: string;
  /** Groups come from the token. */
  groups: string[];
  /** Role is `user`, `viewer` or `admin`. */
  role: "user" | "viewer" | "admin";
  /** Support is whom to ask for help, if the configuration names somebody. */
  support?: Support;
  /** ContentStorage is set while the gateway keeps prompts and answers, so that everybody who signs in can be told. */
  contentStorage?: ContentStorage;
}

/** Support is whom people ask when the gateway refuses them. */
export interface Support {
  /** Name is what the link says, such as a team or a channel. */
  name: string;
  /** URL is where it leads: a page, a chat channel or a `mailto:` address. */
  url: string;
}

/** Budget is the state of one budget of a user. */
export interface Budget {
  /** Name is from the configuration. */
  name: string;
  /** Models is the model group it counts. Empty means every model. */
  models?: string;
  /** SpentMicros is what was spent in this window. */
  spentMicros: number;
  /** LimitMicros includes temporary grants. */
  limitMicros: number;
  /** Unlimited is set when the budget doesn't apply to the user. */
  unlimited?: boolean;
  /** GrantedMicros is the part that comes from temporary grants. */
  grantedMicros?: number;
  /** StartedAt is when the window began. It is missing for a session window that isn't open. */
  startedAt?: string;
  /** ResetsAt is when the window ends. It is missing for a session window that isn't open. */
  resetsAt?: string;
}

/** BudgetList holds every budget of a user. */
export interface BudgetList {
  /** User is the ID. */
  user: string;
  /** Items are in the configured order. */
  items: Budget[];
}

/** Grant is extra money for one user until a window ends. */
export interface Grant {
  /** ID is unique. */
  id: string;
  /** User is the ID. */
  user: string;
  /** Budget is the budget's name. */
  budget: string;
  /** AmountMicros is added to the limit. */
  amountMicros: number;
  /** Reason is required. */
  reason: string;
  /** CreatedBy is the admin's ID. */
  createdBy: string;
  /** CreatedAt is when it was given. */
  createdAt: string;
  /** ExpiresAt is the end of the window. */
  expiresAt: string;
}

/** GrantList lists grants. */
export interface GrantList {
  /** Items are the newest first. */
  items: Grant[];
}

/** User is someone who sent a request, someone the identity provider sent by SCIM, or both. */
export interface User {
  /** ID is `issuer:user`. Someone who never sent a request has `scim:<ID the gateway gave>` until they do. */
  id: string;
  /** Source says how the gateway came to know them. */
  source: "signIn" | "scim" | "both";
  /** Active is false when the identity provider disabled or deleted the account. Someone it never sent is active. */
  active: boolean;
  /** ProvisionedGroups are the groups the identity provider put them in. */
  provisionedGroups: GroupReference[];
  /** ExternalID is the ID the identity provider sent by SCIM. */
  externalId?: string;
  /** UserName is the SCIM user name. */
  userName?: string;
  /** LastSync is the last time the identity provider changed them. It is missing for someone it never sent. */
  lastSync?: string;
  /** Name is for display. */
  name?: string;
  /** Groups are from the last token. */
  groups: string[];
  /** FirstSeen is the first request. It is missing for someone who never sent one. */
  firstSeen?: string;
  /** LastSeen is the last request. */
  lastSeen?: string;
  /** Blocked is set when an admin blocked the user. */
  blocked: boolean;
  /** BlockReason says why. */
  blockReason?: string;
  /** EstimatedRequests counts requests of the last 7 days whose cost is only an estimate. Many of them can mean that someone hangs up early on purpose. */
  estimatedRequests: number;
}

/** GroupReference names a provisioned group. */
export interface GroupReference {
  /** ID is the group's ID in `/api/v1/groups`. */
  id: string;
  /** Name is the display name. */
  name: string;
}

/** Group is a group that rules can name: one the identity provider sent by SCIM, or one from the tokens of people who signed in. */
export interface Group {
  /** ID is the ID the gateway gave a provisioned group, and `token:<name>` for a group from tokens. */
  id: string;
  /** ExternalID is the ID the identity provider has for the group. Rules can name it, and it stays when the group is renamed. */
  externalId?: string;
  /** Name is what rules name. */
  name: string;
  /** Source says where the group comes from. */
  source: "scim" | "token";
  /** Members is how many people are in it. For a group from tokens these are the people whose last token had it. */
  members: number;
  /** LastSync is the last time the identity provider changed the group or its members. It is missing for a group from tokens. */
  lastSync?: string;
  /** UsedBy are the places that name the group: keys of the configuration such as `auth.adminGroups`, and rules of the policies by their kind, file and line, such as `access access/main.sigil:13`. */
  usedBy: string[];
}

/** GroupMember is a person in a group. */
export interface GroupMember {
  /** ID is the user's ID in `/api/v1/users`. */
  id: string;
  /** Name is for display. */
  name: string;
  /** Active is as in User. */
  active: boolean;
}

/** GroupDetail is a group with the people in it. */
export interface GroupDetail extends Group {
  /** People are the members, sorted by name. A large group shows the first 1,000. */
  people: GroupMember[];
}

/** GroupList is every group. */
export interface GroupList {
  /** Items are sorted by name. */
  items: Group[];
}

/** UserList is a page of users. */
export interface UserList {
  /** Items are sorted by name. */
  items: User[];
  /** NextPage is empty at the end. */
  nextPage?: string;
}

/** Upstream is the health of one upstream. */
export interface Upstream {
  /** Name is from the configuration. */
  name: string;
  /** Type is the provider. */
  type: string;
  /** Mock is set for the fake provider of a development setup. Requests to every other upstream reach a real provider, which bills them. */
  mock: boolean;
  /** Residency is where it processes data. */
  residency: string;
  /** Retention is what it was proven to keep. */
  retention: string;
  /** ProvenBy says how. */
  provenBy?: string;
  /** ProvenAt is when the provider last answered. */
  provenAt?: string;
  /** SkippedUntil is set for models that are out after errors. */
  skipped?: SkippedModel[];
  /** Pools are the token quotas. */
  pools?: Pool[];
}

/** SkippedModel is a model that is out at an upstream after errors. */
export interface SkippedModel {
  /** Model is the configured name. */
  model: string;
  /** Until is when it is tried again. */
  until: string;
}

/** Pool is a token quota. */
export interface Pool {
  /** Model is the configured name. */
  model: string;
  /** Used is what counts right now. */
  used: number;
  /** Limit is the most per minute. */
  limit: number;
  /** ConfiguredLimit is higher than Limit while the gateway is careful after a surprising 429. */
  configuredLimit: number;
}

/** FilterProperty is something a filter of the search can name. */
export interface FilterProperty {
  /** Name is what people type. */
  name: string;
  /** Kind is `text`, `number`, `bool`, `time`, `duration` or `list`. */
  kind: string;
  /** Description is one line about it. */
  description: string;
  /** Example is a filter that uses it. */
  example: string;
}

/** FilterPropertyList lists what a filter can name. */
export interface FilterPropertyList {
  /** Items are in the order to offer them in. */
  items: FilterProperty[];
}

/** UpstreamList lists every upstream. */
export interface UpstreamList {
  /** Items are sorted by name. */
  items: Upstream[];
}

/** AuditEntry records what an admin did. */
export interface AuditEntry {
  /** At is when. */
  at: string;
  /** Actor is the admin's ID. */
  actor: string;
  /** ActorName is the admin's name as they last signed in. It is missing for somebody the gateway hasn't seen sending a request. */
  actorName?: string;
  /** Action is such as `user.block`. */
  action: string;
  /** Target is what it was done to. */
  target: string;
  /** TargetName is the name of the person, if the target is one. */
  targetName?: string;
  /** Details depend on the action. */
  details?: Record<string, string>;
}

/** AuditList is a page of entries. */
export interface AuditList {
  /** Items are the newest first. */
  items: AuditEntry[];
  /** NextPage is empty at the end. */
  nextPage?: string;
}

/** Model is an entry of the model hub: a model, what it can do, what it costs and where it runs. */
export interface Model {
  /** Name is what to send as `model`. */
  name: string;
  /** DisplayName is for people. */
  displayName: string;
  /** Description says in a sentence what the model is good for. */
  description?: string;
  /** Vendor is who made the model, such as `Anthropic`. */
  vendor?: string;
  /** Aliases are other names of the model list that a rule answers with this model for the caller. */
  aliases?: string[];
  /** AliasOf is set for a name that a rule answers with another model for the caller, and names that model. Access, limits, price and route are those of that model. */
  aliasOf?: string;
  /** Groups are the model groups it is in. Budgets and access name them. */
  groups?: string[];
  /** Allowed is set when the caller may use the model. */
  allowed: boolean;
  /** Everyone is set when people need no particular group for the model. */
  everyone?: boolean;
  /** GrantedTo are the groups of people who may use the model. */
  grantedTo?: string[];
  /** Auto is set for a name that stands for one of several models. */
  auto?: AutoModel;
  /** ContextWindow is in tokens. 0 means unknown. */
  contextWindow?: number;
  /** MaxOutput is in tokens. 0 means unknown. */
  maxOutput?: number;
  /** Price is what the first upstream charges. It is missing when the model has no route. */
  price?: ModelPrice;
  /** Formats are the API formats the model speaks at its first upstream: `messages`, `responses` or `chat`. The gateway translates the others. */
  formats?: string[];
  /** WebSearch is set when the provider runs web searches itself. */
  webSearch?: boolean;
  /** Retires is the date the provider announced, as `2027-01-31`. */
  retires?: string;
  /** Route are the upstreams the caller's requests would try, in order. */
  route?: ModelRoute[];
  /** RouteRule is the place of the rule that routes the model for the caller, as `file:line`, and RouteReason the reason it states. Both are empty when no rule routes it. */
  routeRule?: string;
  /** RouteReason is the reason the rule states. */
  routeReason?: string;
  /** Metadata is passed on from the configuration. */
  metadata?: Record<string, unknown>;
}

/** AutoModel describes how a name picks its model, once per session. */
export interface AutoModel {
  /** Rules are tried in order. */
  rules?: AutoRule[];
  /** Default is the model when no rule matches. */
  default: string;
}

/** AutoRule picks a model by facts of a session's first request. */
export interface AutoRule {
  /** Model is the model the rule picks. */
  model: string;
  /** MaxPromptBytes matches requests up to this size. 0 matches any. */
  maxPromptBytes?: number;
  /** Tools matches requests with tools if true, without if false. */
  tools?: boolean;
  /** Effort matches requests that ask for one of these efforts. */
  effort?: string[];
}

/** ModelPrice is in US dollars per million tokens. */
export interface ModelPrice {
  /** Free is set for a model that costs nothing. */
  free?: boolean;
  /** Input is the price of new input. */
  input: number;
  /** Output is the price of output, reasoning included. */
  output: number;
  /** CacheRead is the price of input read from the cache. */
  cacheRead: number;
  /** CacheWrite is the price of input written to the five minute cache. */
  cacheWrite: number;
  /** Tiers replace the rates of requests with a long input. */
  tiers?: PriceTier[];
}

/** PriceTier holds the rates above an input size. */
export interface PriceTier {
  /** AboveInputTokens is the input size the tier starts after. */
  aboveInputTokens: number;
  /** Input is the price of new input. */
  input: number;
  /** Output is the price of output. */
  output: number;
  /** CacheRead is the price of input read from the cache. */
  cacheRead: number;
  /** CacheWrite is the price of input written to the five minute cache. */
  cacheWrite: number;
}

/** ModelRoute is one upstream a model can run at. */
export interface ModelRoute {
  /** Upstream is the configured name. */
  upstream: string;
  /** Type is the provider. */
  type: string;
  /** Residency is where it processes data. */
  residency: string;
  /** Retention is what it was proven to keep. */
  retention: string;
  /** Formats are the API formats the model speaks there. */
  formats?: string[];
  /** Price is what this upstream charges. */
  price?: ModelPrice;
  /** SkippedUntil is set while the model is out there after errors. */
  skippedUntil?: string;
  /** ModelID is the string the provider receives. Only viewers and admins get it. */
  modelId?: string;
  /** Pool is the token quota. Only viewers and admins get it. */
  pool?: Pool;
}

/** ModelList lists the models of the hub. */
export interface ModelList {
  /** Items are in the configured order. */
  items: Model[];
}

/** Config is the loaded configuration, for reading. */
export interface Config {
  /** YAML is the file without comments. It holds references to secrets, never the secrets. */
  yaml: string;
  /** Warnings name things that don't stop the gateway, such as limits for people who never signed in. */
  warnings: string[];
}

/** ShadowRun is one comparison of a candidate with the live gateway. */
export interface ShadowRun {
  /** ID is unique. */
  id: string;
  /** Tag names the candidate. */
  tag: string;
  /** Mode is `replay`: the candidate calls no provider. */
  mode: string;
  /** SamplePercent is the share of requests that is copied. */
  samplePercent: number;
  /** StartedBy is the admin's ID. */
  startedBy: string;
  /** StartedAt is when it began. */
  startedAt: string;
  /** EndsAt is when it stops by itself. */
  endsAt: string;
}

/** ShadowDifference is a kind of difference. */
export interface ShadowDifference {
  /** Type is such as `policy`, `route`, `request`, `usage` or `cost`. */
  type: string;
  /** Summary describes it, such as `allow -> deny client_too_old`. */
  summary: string;
  /** Count is how often it happened. */
  count: number;
  /** Examples are request IDs. */
  examples: string[];
}

/** ShadowReport compares a candidate with the live gateway. */
export interface ShadowReport {
  /** Run is what was compared. */
  run: ShadowRun;
  /** Compared counts the requests. */
  compared: number;
  /** Identical counts those without a difference. */
  identical: number;
  /** Dropped counts copies that were not sent, because the candidate was slow. */
  dropped: number;
  /** Failed counts copies the candidate didn't answer. */
  failed: number;
  /** Differences are the most frequent first. */
  differences: ShadowDifference[];
}

/** ShadowReportList lists the runs with their numbers. */
export interface ShadowReportList {
  /** Items are the newest first. */
  items: ShadowReport[];
}

/** Error is the answer to a request that failed. */
export interface Error {
  /** Message says what went wrong. */
  message: string;
  /** Advice says what to do. */
  advice: string[];
  /** Code names the problem for programs, where there is a name for it: `account_deactivated` or `account_not_provisioned`. */
  code?: "account_deactivated" | "account_not_provisioned";
}

/** DecisionReason is why the gateway did something with a request. */
export interface DecisionReason {
  /** Code names the reason for programs. A code never changes its meaning. */
  code: string;
  /** Sentence says it to a person, with the numbers it was decided on. */
  sentence: string;
}

/** DecisionCandidate is a provider the model of a request could have run at. */
export interface DecisionCandidate {
  /** Upstream is the provider. */
  upstream: string;
  /** RunsAs is the name the model has there. It is missing for a provider that was ruled out before the request started. */
  runsAs?: string;
  /** Outcome is `called` for a provider that got at least one call, `skipped` for one that was ruled out, and `unused` for one that was never needed. */
  outcome: "called" | "skipped" | "unused";
  /** Reason says why. */
  reason?: DecisionReason;
}

/** DecisionAttempt is one call to a provider, with what followed it. */
export interface DecisionAttempt {
  /** Upstream is the provider that was called. */
  upstream: string;
  /** ModelID is the name of the model the provider received. */
  modelId?: string;
  /** Endpoint is the API of the provider, where it has more than one. */
  endpoint?: string;
  /** Format is the format the request was sent in. */
  format?: string;
  /** Status is what the provider answered with, or 0 if it didn't. */
  status: number;
  /** Error is how the call failed: `rate_limit`, `server_error`, `timeout`, `auth`, or `stream` for an answer that broke off. */
  error?: "rate_limit" | "server_error" | "timeout" | "auth" | "stream";
  /** FirstByteMillis is the time until the provider began to answer. */
  firstByteMillis?: number;
  /** DurationMillis is the time until the call ended. */
  durationMillis: number;
  /** ProviderRequestID is the ID the provider gave the call. */
  providerRequestId?: string;
  /** Next says why another call followed, or why none did after a failure. */
  next?: DecisionReason;
}

/** DecisionBudget is what a request took from one budget. */
export interface DecisionBudget {
  /** Name is the budget. */
  name: string;
  /** ReservedMicros was held back when the request started, in millionths of a US dollar. */
  reservedMicros: number;
  /** SettledMicros was charged when it ended. */
  settledMicros: number;
}

/** Decision says why a request went where it went. */
export interface Decision {
  /** RequestedModel is the name the program sent. */
  requestedModel: string;
  /** Model is the model behind it. */
  model: string;
  /** Renamed says how the name became the model. It is missing when the program sent the model's own name. */
  renamed?: DecisionReason;
  /** Allowed says what let the person use the model. */
  allowed?: DecisionReason;
  /** Routed says which rule gave the providers and their order. It is missing when no rule routes the model, and for a request from before the gateway kept this. */
  routed?: DecisionReason;
  /** Candidates are the providers of the model in the order of its route. The list is empty for a request from before the gateway kept this. */
  candidates: DecisionCandidate[];
  /** Attempts are the calls to providers in order. */
  attempts: DecisionAttempt[];
  /** Changes are what the gateway changed about the request or the answer. */
  changes?: DecisionReason[];
  /** Budgets are the budgets the request was held against. */
  budgets?: DecisionBudget[];
  /** Refused says why the gateway refused the request, where it did. A request that was refused before it started has no usage event, and this with `status` and `error` is what is known of it. */
  refused?: DecisionReason;
  /** Status is the HTTP status of a request that was refused before it started. */
  status?: number;
  /** Error is the code of the error such a request got. */
  error?: string;
  /** ZeroRetention is set when a rule said that nobody may store the request. Only providers proven to keep nothing could serve it, and the gateway stored nothing of it either. */
  zeroRetention?: boolean;
}

/** RefusedRequest is a request the gateway refused before it started. */
export interface RefusedRequest {
  /** RequestID is the ID the client got with the error, in `X-Aigw-Request-Id`. `/usage/events/{id}/decision` says more about it. */
  requestId: string;
  /** At is when the request arrived. */
  at: string;
  /** User is the ID of the caller. */
  user: string;
  /** UserName is their name, where the gateway knows one. */
  userName?: string;
  /** Endpoint is the path that was called. */
  endpoint?: string;
  /** RequestedModel is the name the program sent. */
  requestedModel?: string;
  /** Model is the model behind it, where the gateway got that far. */
  model?: string;
  /** Status is the HTTP status of the answer. */
  status: number;
  /** Error is the code of the error. */
  error: string;
  /** Reason says why, as a code and a sentence. */
  reason: DecisionReason;
  /** More counts the refusals of the same person that followed this one in the same minute and are not in the list. The gateway records six of a person in a minute at each replica and counts the rest. */
  more?: number;
}

/** RefusedRequestList is a page of refused requests. */
export interface RefusedRequestList {
  /** Items are the newest first. */
  items: RefusedRequest[];
  /** NextPage is empty at the end. */
  nextPage?: string;
  /** NotListed counts the refusals in the whole time asked for that are not in the list, on any page: the sum of every `more`. */
  notListed: number;
}

/** StoredBody is one body of a request as it was on the wire. */
export interface StoredBody {
  /** Format is the API format: `messages`, `responses` or `chat`. */
  format: "messages" | "responses" | "chat";
  /** Body is the JSON text. With the setting `redacted` it has no secrets and no personal data. When `truncated` is set, its texts are cut and end with `[CUT]`, and it is still JSON unless it was none or its fields alone were too long. */
  body: string;
  /** Truncated is set when the gateway kept only a part. */
  truncated?: boolean;
  /** Bytes is the size of the whole body, where it was cut. */
  bytes?: number;
  /** Headers are the headers that came with it, without credentials. */
  headers?: Record<string, string[]>;
}

/** StoredContent is what a request carried. Every read of it is written to the audit log. */
export interface StoredContent {
  /** Sent is the request as the program sent it. */
  sent: StoredBody;
  /** Forwarded is the request as the provider got it, where the gateway translated or changed it. */
  forwarded?: StoredBody;
  /** Answer is the answer as the program got it. A stream is put together into its final message. */
  answer?: StoredBody;
}

/** ContentStorage says that the gateway keeps prompts and answers. */
export interface ContentStorage {
  /** RetentionHours is how long they are kept. */
  retentionHours: number;
  /** Readers is how many people the gateway knows who may read them. */
  readers: number;
}

/** Discovery is what a program needs to know to use a gateway, given nothing but its address. The gateway serves the addresses and the sign-in at `/.well-known/ai-gateway` to anyone, because a program reads them before it can sign in. Everything else, and above all the list of models, is only for people who signed in. */
export interface Discovery {
  /** Gateway is the address for requests to models. */
  gateway: string;
  /** Dashboard is the address of the web UI and the admin API. */
  dashboard?: string;
  /** SignIn says how to get a token. It is missing when the operator didn't configure an app for programs. */
  signIn?: DiscoverySignIn;
  /** Formats are the API formats the gateway serves: `messages`, `responses` and `chat`. Only people who signed in get them. */
  formats?: string[];
  /** Version is the gateway's release. Only people who signed in get it. */
  version?: string;
}

/** DiscoverySignIn is a public app at the company's sign-in. */
export interface DiscoverySignIn {
  /** Issuer is the address of the OIDC issuer. */
  issuer: string;
  /** ClientID identifies the app. It is not a secret. */
  clientId: string;
  /** Scopes are what to request. */
  scopes: string[];
  /** Token is the token the gateway wants: `access` or `id`. */
  token: string;
}

/** Attempt is one call to a provider within a request. */
export interface Attempt {
  /** Upstream is the provider that was called. */
  upstream: string;
  /** Kind is how the call failed: `rate_limit`, `server_error`, `timeout`, `auth`, or `stream` for an answer that broke off. It is missing when the provider answered. */
  kind?: "rate_limit" | "server_error" | "timeout" | "auth" | "stream";
  /** Status is what the provider answered with, when it did. */
  status?: number;
  /** Millis is the time until the first byte, or until the call failed. */
  millis: number;
}

/** HealthReport says how the providers did over a span of time. */
export interface HealthReport {
  /** From is the first moment, rounded down to a step. */
  from: string;
  /** To is not included. */
  to: string;
  /** StepSeconds is the length of a bucket. Buckets start at multiples of it since the Unix epoch. */
  stepSeconds: number;
  /** Buckets holds one entry for each step and provider that had traffic, oldest first. */
  buckets: HealthBucket[];
  /** Failovers counts the requests that called more than one provider, most frequent first. */
  failovers: Failover[];
  /** Breaks lists the times a model was taken out at a provider, newest first, including the ones still open. */
  breaks: Break[];
  /** Refusals counts the requests the gateway refused before they started, by error code, most frequent first. These are counts only: such a request leaves no usage event, so there is nothing to list. */
  refusals: Refusal[];
}

/** Refusal counts the requests that were refused with one error code before they started. */
export interface Refusal {
  /** Code is the error code the clients got, as in the header `X-Aigw-Error`. */
  code: string;
  /** Side says whose the refusal is: `rule`, `request` or `gateway`. */
  side: string;
  /** Count is how many there were. */
  count: number;
}

/** HealthBucket is one step of one provider. */
export interface HealthBucket {
  /** Start is the beginning of the step. */
  start: string;
  /** Upstream is the provider. It is empty for requests the gateway ended before it called one. */
  upstream: string;
  /** Requests counts the requests that ended here: answered here, or failed here as the last provider tried. */
  requests: number;
  /** Failed counts those of them with a status of 400 or more, by side. */
  failed: SideCounts;
  /** Refused counts the requests the gateway refused before they started, by side. It is only filled in the bucket without an upstream. Unlike every other number here, these have no usage events behind them and are not part of Requests: a search for them finds nothing. */
  refused: SideCounts;
  /** Attempts counts the calls to this provider, including the ones another provider made up for. */
  attempts: number;
  /** FailedAttempts counts the calls that failed, by kind. */
  failedAttempts: KindCounts;
  /** Rescued counts failed calls whose request was answered after all, here or elsewhere. */
  rescued: number;
  /** FirstByteP50Millis is the median wait for the first byte of the calls that were answered, 0 without any. It is read from counts in slots of fixed width, so it is exact to about a fifth of its value. */
  firstByteP50Millis: number;
  /** FirstByteP95Millis is the wait that 19 of 20 answered calls stayed under. */
  firstByteP95Millis: number;
}

/** SideCounts counts failed requests by whose failure it was. */
export interface SideCounts {
  /** Provider counts the failures of providers. */
  provider: number;
  /** Gateway counts the gateway's own failures. */
  gateway: number;
  /** Rule counts the requests the gateway refused as it was set up to. */
  rule: number;
  /** Request counts the requests no provider accepts, and clients that left. */
  request: number;
}

/** KindCounts counts failed calls to a provider by kind. */
export interface KindCounts {
  /** RateLimit counts the calls the provider was too busy for. */
  rate_limit?: number;
  /** ServerError counts errors inside the provider and broken connections. */
  server_error?: number;
  /** Timeout counts the calls without a first byte in time. */
  timeout?: number;
  /** Auth counts the calls where the gateway's login was refused. */
  auth?: number;
  /** Stream counts the answers that began and then broke off. */
  stream?: number;
}

/** Failover counts requests of a model that went from one provider to another for the same reason. */
export interface Failover {
  /** Model is the configured name. */
  model: string;
  /** From is the provider that failed first. */
  from: string;
  /** To is the provider that answered. It is empty when none did. */
  to: string;
  /** Kind is how the first provider failed. */
  kind: "rate_limit" | "server_error" | "timeout" | "auth" | "stream";
  /** Requests counts them. */
  requests: number;
  /** LostMillis adds up the time spent on calls that failed. Divide it by Requests for the average. */
  lostMillis: number;
}

/** Break is one time the circuit breaker took a model out at a provider. */
export interface Break {
  /** Upstream is the provider. */
  upstream: string;
  /** Model is the configured name of the request that tripped it. */
  model: string;
  /** OpenedAt is when the model was taken out. A model that is taken out again before a request was answered there stays in the same break. */
  openedAt: string;
  /** ClosedAt is when a request was answered there again, which is what ends a break. It is missing until then: after Until the gateway sends requests there again, and the first of them shows whether the provider is back. */
  closedAt?: string;
  /** Until is how long the gateway sends nothing there. It can be in the past while ClosedAt is missing: then nobody has asked for the model since, or the first request is still running. */
  until: string;
  /** Kind is the kind of failure that opened it. */
  kind: "rate_limit" | "server_error" | "timeout" | "auth" | "stream";
  /** Failures is how many calls failed in a row before the model was taken out, added up over the times that happened in this break. */
  failures: number;
  /** LastStatus is the HTTP status of the last failed call, when there was an answer. */
  lastStatus?: number;
  /** LastMessage is what the provider said, shortened and without secrets. */
  lastMessage?: string;
  /** LastRequestID is a request that failed this way, to look up. */
  lastRequestId?: string;
}

/** ToolServer is an MCP server behind the gateway, as the person who asks sees it. */
export interface ToolServer {
  /** Key names the server in addresses and commands. */
  key: string;
  /** Title is what people call it. */
  title: string;
  /** Description says in a sentence what it is for. */
  description?: string;
  /** URL is the address a client connects to. */
  url: string;
  /** CallsPerMinute is how many of the server's tools the person may call within a minute. A server without a limit has none. */
  callsPerMinute?: number;
  /** SignIn is `personal` if every person signs in to the server themselves, and `none` if there is nothing for them to do. */
  signIn: string;
  /** Status is `ready`, `connected`, `not_connected` or `expired`. */
  status: string;
  /** Scopes are the permissions the person gave the gateway. */
  scopes?: string[];
  /** ConnectedAt is when the person gave their consent. */
  connectedAt?: string;
  /** RenewedAt is when the gateway last got new tokens from the server. */
  renewedAt?: string;
  /** Tools is `pinned` if people get the tools an administrator approved, and `open` if they get whatever the server lists. */
  tools: "pinned" | "open";
  /** ToolCount is how many tools of a server with pinned tools are approved. */
  toolCount?: number;
  /** Waiting is how many tools wait for an administrator: new ones, changed ones and approved ones the server dropped. Only viewers and administrators get it. */
  waiting?: number;
  /** Off is set while nobody reaches the server, because an administrator switched it or all of MCP off. Only viewers and administrators are told who did. */
  off?: ToolStop;
}

/** ToolServerList is a list of MCP servers. */
export interface ToolServerList {
  /** Items are the servers the person may use. */
  items: ToolServer[];
  /** Address is the one address at which a client finds the tools of all of them. It is empty without servers. */
  address?: string;
}

/** ToolConnectionStart is where a person gives their consent. */
export interface ToolConnectionStart {
  /** URL is the consent page of the server. It works once, for ten minutes, and only in the browser of the person it was made for. */
  url: string;
  /** ExpiresAt is when the link stops working. */
  expiresAt: string;
}

/** ToolConnectionEnd says what a disconnect did. */
export interface ToolConnectionEnd {
  /** Removed is true if there was a sign-in, which the gateway has now deleted. */
  removed: boolean;
  /** Revoked is true if the server was told and took its tokens back. Without that, the person's consent still stands at the server, and only they can remove it there. */
  revoked: boolean;
}

/** ToolReview is the tools of one MCP server, for the people who decide which of them everyone gets. */
export interface ToolReview {
  /** Server is the key of the MCP server. */
  server: string;
  /** CheckedAt is when the gateway last asked the server for its tools. It is missing before the first look. */
  checkedAt?: string;
  /** CheckedBy is whose sign-in the gateway used, for a server every person signs in to themselves. */
  checkedBy?: string;
  /** Problem is why the last look failed. The tools are then as they were at the look before. */
  problem?: string;
  /** Skipped are tools the server lists that can't be offered to anyone. */
  skipped?: SkippedTool[];
  /** Waiting is how many tools wait for a decision. */
  waiting: number;
  /** Tools are the tools by name. */
  tools: ReviewedTool[];
}

/** SkippedTool is a tool that can't be offered to anyone. */
export interface SkippedTool {
  /** Name is the tool's name, as far as it can be shown. */
  name: string;
  /** Reason says why it was left out. */
  reason: string;
}

/** ReviewedTool is one tool in a review. */
export interface ReviewedTool {
  /** Name is the tool's name. */
  name: string;
  /** State is `approved`, `new`, `changed`, `gone` or `revoked`. */
  state: "approved" | "new" | "changed" | "gone" | "revoked";
  /** Offered is what the server lists now. It is missing for a tool the server dropped. */
  offered?: ToolDefinition;
  /** Approved is what people get. It is missing for a tool nobody approved. */
  approved?: ToolDefinition;
  /** By is who approved the tool or took the approval back, and At when. */
  by?: string;
  at?: string;
  /** OfferedAt is when the server first listed the tool in this form. */
  offeredAt?: string;
  /** Warnings are what a reviewer should know before approving. */
  warnings?: string[];
}

/** ToolDefinition is one definition of a tool. */
export interface ToolDefinition {
  /** Hash names the definition. An approval names the hash it is for. */
  hash: string;
  /** Definition is the definition as a client gets it. */
  definition: Record<string, unknown>;
  /** ReadOnly, Destructive, Idempotent and OpenWorld are the server's own claims about the tool, with the protocol's defaults: a tool that doesn't say it only reads may change and destroy things. */
  readOnly: boolean;
  destructive: boolean;
  idempotent: boolean;
  openWorld: boolean;
  /** Cleaned is how many invisible characters the gateway removed. */
  cleaned?: number;
}

/** ToolApproval approves tools of a server. */
export interface ToolApproval {
  /** Tools are the tools to approve. */
  tools: ToolApprovalItem[];
}

/** ToolApprovalItem names one definition. */
export interface ToolApprovalItem {
  /** Name is the tool's name. */
  name: string;
  /** Hash is the hash of the offered definition the reviewer read. It is empty for a tool the server dropped, which is then taken away. */
  hash: string;
}

/** ToolApprovalResult says what an approval did. */
export interface ToolApprovalResult {
  /** Approved are the tools that are approved now. */
  approved: string[];
  /** Changed are the tools whose definition is no longer the one that was named. They are as they were. */
  changed: string[];
  /** Review is the server's tools after the approval. */
  review: ToolReview;
}

/** ToolRevocation says what taking an approval back did. */
export interface ToolRevocation {
  /** Revoked is true if the tool had an approval. */
  revoked: boolean;
}

/** ToolCall is the record of one call of a tool of an MCP server. It has no arguments and no result. */
export interface ToolCall {
  /** ID names the call. */
  id: string;
  /** At is when the call arrived. */
  at: string;
  /** User is the ID of who called, and UserName their name, where the gateway knows one. */
  user: string;
  userName?: string;
  /** Client and ClientVersion are the program that called, as far as its headers say. */
  client?: string;
  clientVersion?: string;
  /** Session is the session of a client of an older revision of the protocol. The current revision has none. */
  session?: string;
  /** Revision is the revision of the protocol the client spoke. */
  revision?: string;
  /** Server is the key of the MCP server, and Tool the name of the tool. */
  server: string;
  tool: string;
  /** Decision is `allowed`, `flagged`, `redacted` or `denied`. */
  decision: string;
  /** Reason is the code of the rule or check that decided: `not_approved`, `secret_found`, or the reason a rule gave. Rule is the file and line of that rule, such as `tool/main.sigil:6`. */
  reason?: string;
  rule?: string;
  /** Why says the same in a sentence. A call nothing objected to has none. */
  why?: string;
  /** Secrets are the kinds of secrets found in the arguments, never the secrets themselves. */
  secrets?: string[];
  /** Status is the HTTP status the client got. A call the gateway refuses has 200, because the refusal is a tool result. */
  status: number;
  /** DurationMillis is how long the call took. */
  durationMillis: number;
  /** ArgumentBytes is the size of the arguments. */
  argumentBytes: number;
}

/** ToolCallList is a page of tool calls, the newest first. */
export interface ToolCallList {
  /** Items are the calls. */
  items: ToolCall[];
  /** NextPage is the `page` of the next request, or empty at the end. */
  nextPage?: string;
}

/** ToolStop is one switch an administrator pulled. */
export interface ToolStop {
  /** At is when. */
  at: string;
  /** By is the ID of the administrator. */
  by?: string;
  /** ByName is their name, where the gateway knows one. */
  byName?: string;
  /** Reason is what they wrote. People whose requests are refused are told it. */
  reason?: string;
}

/** ToolControl is what is switched off about MCP, and the servers. */
export interface ToolControl {
  /** Off is set while every MCP request is refused. */
  off?: ToolStop;
  /** Servers are the MCP servers, sorted by key. */
  servers: ControlledServer[];
  /** Disconnected is how many sign-ins the request that got this answer removed. */
  disconnected?: number;
}

/** ControlledServer is an MCP server as an administrator switches it. */
export interface ControlledServer {
  /** Key is the key in the configuration, and Title what people see. */
  key: string;
  title: string;
  /** SignIn is `personal` for a server every person signs in to themselves, and `shared` for the others. */
  signIn: string;
  /** Disabled is set while nobody reaches the server. */
  disabled?: ToolStop;
  /** Connected is how many people have a sign-in at the server. */
  connected: number;
}

/** ToolStopOrder switches MCP, or one server, off. */
export interface ToolStopOrder {
  /** Reason is why. People whose requests are refused are told it. */
  reason: string;
  /** Disconnect also removes the sign-in of everyone at the server, for a server that is switched off. */
  disconnect?: boolean;
}

/** PersonConnection is one person's sign-in at an MCP server. */
export interface PersonConnection {
  /** User is the ID of the person, and UserName their name, where the gateway knows one. */
  user: string;
  userName?: string;
  /** Server is the key of the MCP server. */
  server: string;
  /** Lost is true if the server no longer accepts the sign-in. */
  lost?: boolean;
  /** ConnectedAt is when the person gave their consent, and RenewedAt when the gateway last got new tokens. */
  connectedAt: string;
  renewedAt: string;
}

/** PersonConnectionList is the sign-ins people have at MCP servers. */
export interface PersonConnectionList {
  /** Items are sorted by server and person. */
  items: PersonConnection[];
  /** Truncated is true if there are more than the list holds. */
  truncated?: boolean;
}

/** ToolDisconnectionOrder cuts a person off from MCP servers. */
export interface ToolDisconnectionOrder {
  /** User is the ID of the person. */
  user: string;
  /** Server is the key of one MCP server. Empty means all of them. */
  server?: string;
  /** Reason is why, for the audit log. */
  reason?: string;
}

/** ToolDisconnection says what cutting a person off did. */
export interface ToolDisconnection {
  /** Removed are the sign-ins the gateway deleted. */
  removed: RemovedConnection[];
}

/** RemovedConnection is a sign-in the gateway deleted. */
export interface RemovedConnection {
  /** Server is the key of the MCP server. */
  server: string;
  /** Revoked is true if the server confirmed that it no longer accepts the tokens. Without that, the person's consent still stands there. */
  revoked: boolean;
}

/** ToolSession is a session of a client of an older revision of the protocol, as the calls made in it show it. */
export interface ToolSession {
  /** Session is the session ID. */
  session: string;
  /** User is the ID of the person, and UserName their name, where the gateway knows one. */
  user: string;
  userName?: string;
  /** Server is the key of the MCP server, and Client the program. */
  server: string;
  client?: string;
  /** First and Last are when its first and its last call arrived. */
  first: string;
  last: string;
  /** Calls is how many calls it made, and Denied how many of them the gateway refused. */
  calls: number;
  denied: number;
  /** Ended is set for a session an administrator ended. */
  ended?: ToolStop;
}

/** ToolSessionList is the sessions of the last day, the one with the newest call first. */
export interface ToolSessionList {
  /** Items are the sessions. */
  items: ToolSession[];
}

/** ToolSessionEndOrder ends a session. */
export interface ToolSessionEndOrder {
  /** Session is the session ID. */
  session: string;
  /** Reason is why, for the audit log. */
  reason?: string;
}

/** ClientAuthorization is what a program asks a person to allow: its access to one MCP server in their name. The consent page shows it. */
export interface ClientAuthorization {
  /** ID identifies the request. */
  id: string;
  /** Problem says why the request can't be answered at all, such as a program the gateway doesn't know. Everything else is empty then. */
  problem?: string;
  /** Client is the program's name, and ClientID what it calls itself. */
  client?: string;
  clientId?: string;
  /** Known says how the gateway knows the program: `entered` by an administrator, `document` for one that describes itself at the address that is its ID, or `registered` for one that registered itself, whose name is only what it said. */
  known?: "entered" | "document" | "registered";
  /** RedirectTo is where the browser goes afterwards: a host name, `this computer`, or the app that registered a scheme. */
  redirectTo?: string;
  /** Server is the key of the MCP server and ServerTitle its name. */
  server?: string;
  serverTitle?: string;
  /** Allowed is false if the caller may not use the server, so that a yes would be refused. */
  allowed: boolean;
  /** Days is how long a yes lasts before the program asks again, in days, and Hours the same for less than two days. */
  days?: number;
  hours?: number;
}

/** ClientDecision is a person's answer to a ClientAuthorization. */
export interface ClientDecision {
  /** Allow is the yes or the no. */
  allow: boolean;
}

/** ClientRedirect is where the browser goes with the answer. */
export interface ClientRedirect {
  /** Redirect is the address of the program, with the answer. */
  redirect: string;
}

/** ClientGrant is a program a person allowed to use one MCP server. */
export interface ClientGrant {
  /** ID identifies it. */
  id: string;
  /** User is the person and UserName their name. */
  user: string;
  userName?: string;
  /** Client is the program's name, and ClientID what it calls itself. */
  client: string;
  clientId: string;
  /** Server is the key of the MCP server and ServerTitle its name. */
  server: string;
  serverTitle?: string;
  /** CreatedAt is when the person said yes, UsedAt when the program last renewed its token, and ExpiresAt when it has to ask again. */
  createdAt: string;
  usedAt: string;
  expiresAt: string;
}

/** ClientGrantList is the programs a person allowed. */
export interface ClientGrantList {
  /** Items are the most recently used first. */
  items: ClientGrant[];
  /** Enabled is false on a gateway where programs can't sign in this way, so that a page can leave the list out. */
  enabled: boolean;
}

/** Usage counts tokens. The fields don't overlap. */
export interface Usage {
  /** Input is new input. */
  input: number;
  /** Output includes reasoning. */
  output: number;
  /** CacheRead is input read from a cache. */
  cacheRead: number;
  /** CacheWrite is input written to a cache for five minutes. */
  cacheWrite: number;
  /** CacheWrite1h is input written to a cache for an hour. */
  cacheWrite1h: number;
}

/** UsageEvent is one request. It never holds prompts or answers. */
export interface UsageEvent {
  /** Cursor orders events by when they were stored. */
  cursor: number;
  /** RequestID is unique. A later event with the same one replaces it. */
  requestId: string;
  /** StartedAt is when the request arrived. */
  startedAt: string;
  /** User is the caller's ID. */
  user: string;
  /** UserName is for display. */
  userName?: string;
  /** Groups are the caller's groups at that time. */
  groups?: string[];
  /** Client is the program. */
  client?: string;
  /** ClientVersion is its version. */
  clientVersion?: string;
  /** Session groups the requests of a conversation. */
  session?: string;
  /** Agent is the subagent within the session, if the client says so. */
  agent?: string;
  /** AgentName is what the program calls the subagent or its kind, such as `review`. Most programs send none. */
  agentName?: string;
  /** AgentParent is the agent that started this subagent, as that one's `agent`. It is empty for a subagent of the main agent, and where the program doesn't say. */
  agentParent?: string;
  /** Content says whether the gateway keeps what this request carried: `readable` when the caller may open it, `restricted` when it is kept but not for them. It is missing when nothing is kept. */
  content?: "readable" | "restricted";
  /** ContentNotKept says why nothing is kept of this request on a gateway that keeps content: `policy` when a rule of zero data retention forbade it, `expired` when `store.keepContent` has passed, `pending` when the request is so new that a worker may still be storing it. It is missing when content is kept, when the gateway keeps none at all, and when the gateway can't tell: the setting was off then, or the content was lost on its way. */
  contentNotKept?: "policy" | "expired" | "pending";
  /** Endpoint is the API that was called. */
  endpoint: string;
  /** RequestedModel is the name the client sent. */
  requestedModel: string;
  /** Model is the model behind it. */
  model: string;
  /** Upstream is where it ran. */
  upstream: string;
  /** Retention is what the upstream was proven to keep. */
  retention: string;
  /** Status is the HTTP status the client received. */
  status: number;
  /** Error is a short code of what went wrong, such as `upstream_timeout`. */
  error?: string;
  /** Side says whose failure it was: `provider`, `gateway`, `rule` or `request`. It is missing for a request that worked, and for requests from before the gateway recorded it. */
  side?: "provider" | "gateway" | "rule" | "request";
  /** FirstByteMillis is the time until the provider answered. */
  firstByteMillis: number;
  /** DurationMillis is the time until the last byte. */
  durationMillis: number;
  /** Attempts counts the calls to providers. */
  attempts: number;
  /** Tags are the tags the program put on the request, in the headers `X-Aigw-Tags` or `X-Litellm-Tags`. */
  tags?: string[];
  /** Tried lists the calls to providers in order. */
  tried?: Attempt[];
  /** Usage counts the tokens. */
  usage: Usage;
  /** CostMicros is what was charged. */
  costMicros: number;
  /** Kind is `final`, `partial` or `estimated`. */
  kind: "final" | "partial" | "estimated";
  /** Findings lists what policies and secret detection reported. */
  findings?: Finding[];
}

/** Finding is a decision of a policy. */
export interface Finding {
  /** Decision is what the policy chose, such as `flag`. */
  decision: string;
  /** Reason is the rule's reason code. */
  reason: string;
  /** Rule is the file and line of the rule. */
  rule?: string;
  /** Detector is set for secrets. */
  detector?: string;
}

/** UsageEventList is a page of events. */
export interface UsageEventList {
  /** Items are in the order of their cursors. */
  items: UsageEvent[];
  /** NextCursor continues after this page. Poll with it again later. */
  nextCursor: number;
}

/** UsageSummaryRow is a total. */
export interface UsageSummaryRow {
  /** Key holds the value of every dimension that was grouped by. */
  key: Record<string, string>;
  /** Requests counts them. */
  requests: number;
  /** Errors counts requests with a status of 400 or more. */
  errors: number;
  /** UpstreamErrors counts the failed requests that a provider failed, and not the gateway or the client. They are part of Errors. */
  upstreamErrors: number;
  /** Failovers counts the requests that needed more than one provider. */
  failovers: number;
  /** Usage counts the tokens. */
  usage: Usage;
  /** CostMicros is the total. */
  costMicros: number;
  /** DurationMillis adds up the time until the last byte of every request. Divide it by Requests for the average. */
  durationMillis: number;
  /** FirstByteMillis adds up the time until the provider answered. */
  firstByteMillis: number;
}

/** UsageSummary groups usage. */
export interface UsageSummary {
  /** From and To bound the time. To is not included. */
  from: string;
  /** To is the end. */
  to: string;
  /** GroupBy lists the dimensions: user, group, model, upstream, client, session, day or hour. */
  groupBy: string[];
  /** Others is set when `top` cut the list: so many values of the first dimension are added up in the rows whose key for it is empty. */
  others?: number;
  /** Items are the rows, most expensive first; by time when day or hour is the first dimension. */
  items: UsageSummaryRow[];
}

/** Session is a conversation. */
export interface Session {
  /** ID is the session's key. */
  id: string;
  /** User is the caller's ID. */
  user: string;
  /** UserName is for display. */
  userName?: string;
  /** Client is the program. */
  client?: string;
  /** Models lists what it used. */
  models: string[];
  /** StartedAt is the first request. */
  startedAt: string;
  /** EndedAt is the end of the last request. */
  endedAt: string;
  /** Requests counts them. */
  requests: number;
  /** Errors counts requests with a status of 400 or more. */
  errors: number;
  /** Usage counts the tokens. */
  usage: Usage;
  /** CostMicros is the total. */
  costMicros: number;
}

/** SessionList is a page of sessions. */
export interface SessionList {
  /** Items are the newest first, unless sorted by cost. */
  items: Session[];
  /** Total adds up every session the question matches, not only this page. It comes with the first page. */
  total?: SessionTotal;
  /** NextPage is empty at the end. */
  nextPage?: string;
}

/** SessionTotal adds up sessions. */
export interface SessionTotal {
  /** Sessions counts them. */
  sessions: number;
  /** Requests counts their requests. */
  requests: number;
  /** Errors counts the failed ones. */
  errors: number;
  /** CostMicros is what they cost together. */
  costMicros: number;
}

/** SessionDetail is a session with its requests. */
export interface SessionDetail extends Session {
  /** Events are in the order they started. */
  events: UsageEvent[];
}

/** Fields that hold lists. Go writes an empty list as null unless the server takes care. */
export const arrayFields: ReadonlySet<string> = new Set([
  "advice",
  "aliases",
  "approved",
  "attempts",
  "breaks",
  "buckets",
  "budgets",
  "candidates",
  "changed",
  "changes",
  "differences",
  "effort",
  "events",
  "examples",
  "failovers",
  "findings",
  "formats",
  "grantedTo",
  "groupBy",
  "groups",
  "items",
  "models",
  "people",
  "pools",
  "provisionedGroups",
  "refusals",
  "removed",
  "route",
  "rules",
  "scopes",
  "secrets",
  "servers",
  "skipped",
  "tags",
  "tiers",
  "tools",
  "tried",
  "usedBy",
  "warnings",
]);
