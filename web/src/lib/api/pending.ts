// Shapes the gateway is about to serve and that `types.gen.ts` doesn't have
// yet. They are this UI's proposal. When the gateway's own types arrive,
// replace each one here by an import from `types.gen.ts` and delete the file
// once it is empty.
import type { Me, UsageEvent } from "./types.gen";

/** A reason the gateway gives: a code that never changes, and a sentence for people. */
export interface Reason {
  code: string;
  sentence: string;
}

/** One provider the model could have run at, in the order the gateway considered them. */
export interface Candidate {
  upstream: string;
  /** The name the model has at that provider. */
  runsAs?: string;
  /** `called` got at least one call, `skipped` was ruled out before, `unused` is further down and was never needed. */
  outcome: "called" | "skipped" | "unused";
  /** Why it was called or skipped. */
  reason?: Reason;
}

/** One call to a provider. */
export interface DecisionAttempt {
  upstream: string;
  status: number;
  /** Missing when the provider never started to answer. */
  firstByteMillis?: number;
  durationMillis: number;
  /** The ID the provider gave the call, for its support. */
  providerRequestId?: string;
  /** Why the gateway went on to another call after this one. */
  next?: Reason;
}

/** What a request took from one budget. */
export interface BudgetCharge {
  name: string;
  /** Held back when the request started. */
  reservedMicros: number;
  /** Charged when it ended. */
  settledMicros: number;
}

/** Why a request went where it went. `GET /api/v1/usage/events/{id}/decision`. */
export interface Decision {
  requestedModel: string;
  model: string;
  /** How the name the program sent became the model: an alias, or the rule of an automatic model. */
  renamed?: Reason;
  /** What allowed the person to use the model. */
  allowed?: Reason;
  candidates: Candidate[];
  attempts: DecisionAttempt[];
  /** What the gateway changed about the request or the answer. */
  changes?: Reason[];
  budgets?: BudgetCharge[];
}

/** One body as it was on the wire. */
export interface StoredBody {
  format: "messages" | "responses" | "chat";
  /** The JSON text. It may end early when `truncated` is set. */
  body: string;
  /** Set when the gateway kept only the start. */
  truncated?: boolean;
  /** The size of the whole body. */
  bytes?: number;
}

/** What a request carried. `GET /api/v1/usage/events/{id}/content`. Reading it is audited. */
export interface StoredContent {
  /** As the program sent it. */
  sent: StoredBody;
  /** As the provider got it, when the gateway translated or changed it. */
  forwarded?: StoredBody;
  /** The answer, as the program got it. */
  answer?: StoredBody;
}

/** A request with what the gateway says about its stored content. */
export type EventWithContent = UsageEvent & {
  /** `readable` when the caller may open it, `restricted` when it is kept but not for them. Missing when nothing is kept. */
  content?: "readable" | "restricted";
};

/** The caller, with what every signed-in person is told while the gateway keeps content. */
export type MeWithContent = Me & {
  contentStorage?: {
    /** How long prompts and answers are kept. */
    retentionHours: number;
    /** How many people may read them. */
    readers: number;
  };
};
