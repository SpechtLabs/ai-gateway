// Written by scripts/gen-types.ts from api/v1alpha1. Don't edit it.
// Run `pnpm gen:types` after a change to the Go types.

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

/** User is someone who signed in at least once. */
export interface User {
  /** ID is `issuer:user`. */
  id: string;
  /** Name is for display. */
  name?: string;
  /** Groups are from the last token. */
  groups: string[];
  /** FirstSeen is the first request. */
  firstSeen: string;
  /** LastSeen is the last request. */
  lastSeen: string;
  /** Blocked is set when an admin blocked the user. */
  blocked: boolean;
  /** BlockReason says why. */
  blockReason?: string;
  /** EstimatedRequests counts requests of the last 7 days whose cost is only an estimate. Many of them can mean that someone hangs up early on purpose. */
  estimatedRequests: number;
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
  /** Action is such as `user.block`. */
  action: string;
  /** Target is what it was done to. */
  target: string;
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
  /** Aliases are other names that reach this model. */
  aliases?: string[];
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
  /** Error is a short code of what went wrong, such as `budget`. */
  error?: string;
  /** FirstByteMillis is the time until the provider answered. */
  firstByteMillis: number;
  /** DurationMillis is the time until the last byte. */
  durationMillis: number;
  /** Attempts counts the calls to providers. */
  attempts: number;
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
  /** NextPage is empty at the end. */
  nextPage?: string;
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
  "differences",
  "effort",
  "events",
  "examples",
  "findings",
  "formats",
  "grantedTo",
  "groupBy",
  "groups",
  "items",
  "models",
  "pools",
  "route",
  "rules",
  "scopes",
  "skipped",
  "tiers",
  "warnings",
]);
