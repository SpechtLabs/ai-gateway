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

/** Model is a model the caller may use. */
export interface Model {
  /** Name is what to send as `model`. */
  name: string;
  /** DisplayName is for people. */
  displayName: string;
  /** ContextWindow is in tokens. 0 means unknown. */
  contextWindow?: number;
  /** MaxOutput is in tokens. 0 means unknown. */
  maxOutput?: number;
  /** Metadata is passed on from the configuration. */
  metadata?: Record<string, unknown>;
}

/** ModelList lists the caller's models. */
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
}

/** UsageSummary groups usage. */
export interface UsageSummary {
  /** From and To bound the time. To is not included. */
  from: string;
  /** To is the end. */
  to: string;
  /** GroupBy lists the dimensions: user, group, model, upstream, client, session or day. */
  groupBy: string[];
  /** Items are the rows, most expensive first; by day when that is the first dimension. */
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
  "differences",
  "events",
  "examples",
  "findings",
  "groupBy",
  "groups",
  "items",
  "models",
  "pools",
  "skipped",
  "warnings",
]);
