// Says which events and sessions a query matches. The mock API uses it. It is
// also the reference for the server's SQL, with the same test cases.
import type { Session, UsageEvent } from "../api/types.gen.ts";
import type { Operator, Term } from "./grammar.ts";

export function matchesEvent(terms: Term[], event: UsageEvent): boolean {
  return terms.every((term) => {
    switch (term.field) {
      case "text":
        return contains(event.requestId, term.value) || contains(event.session, term.value);
      case "session":
        return term.any.some((value) => contains(event.session, value));
      case "user":
        return term.any.some((value) => contains(event.user, value) || contains(event.userName, value));
      case "cost":
        return compare(event.costMicros, term.op, term.value);
      case "duration":
        return compare(event.durationMillis, term.op, term.value);
      case "after":
        return Date.parse(event.startedAt) >= Date.parse(term.value);
      case "before":
        return Date.parse(event.startedAt) < Date.parse(term.value);
      default:
        return matchesRequest(term, event);
    }
  });
}

/**
 * A session matches when its totals satisfy the filters about the session, and
 * a single one of its requests satisfies all filters about requests.
 */
export function matchesSession(terms: Term[], session: Session, events: UsageEvent[]): boolean {
  const requestTerms: Term[] = [];

  for (const term of terms) {
    let matched = true;
    switch (term.field) {
      case "text":
        matched = contains(session.id, term.value) || events.some((event) => contains(event.requestId, term.value));
        break;
      case "session":
        matched = term.any.some((value) => contains(session.id, value));
        break;
      case "user":
        matched = term.any.some((value) => contains(session.user, value) || contains(session.userName, value));
        break;
      case "cost":
        matched = compare(session.costMicros, term.op, term.value);
        break;
      case "duration":
        matched = compare(Date.parse(session.endedAt) - Date.parse(session.startedAt), term.op, term.value);
        break;
      case "after":
        matched = Date.parse(session.startedAt) >= Date.parse(term.value);
        break;
      case "before":
        matched = Date.parse(session.startedAt) < Date.parse(term.value);
        break;
      default:
        requestTerms.push(term);
    }
    if (!matched) return false;
  }

  return requestTerms.length === 0 || events.some((event) => requestTerms.every((term) => matchesRequest(term, event)));
}

/** Handles the filters that always look at one request. */
function matchesRequest(term: Term, event: UsageEvent): boolean {
  switch (term.field) {
    case "model":
      return term.any.some((value) => contains(event.model, value) || contains(event.requestedModel, value));
    case "upstream":
      return term.any.some((value) => contains(event.upstream, value));
    case "client":
      return term.any.some((value) => contains(event.client, value));
    case "group":
      return term.any.some((value) => event.groups?.some((group) => group.toLowerCase() === value.toLowerCase()));
    case "status":
      return term.any.some((value) => {
        if (value === "error") return event.status >= 400;
        if (value === "ok") return event.status < 400;
        return event.status === value;
      });
    default:
      return false;
  }
}

function contains(text: string | undefined, part: string): boolean {
  return (text ?? "").toLowerCase().includes(part.toLowerCase());
}

function compare(left: number, op: Operator, right: number): boolean {
  switch (op) {
    case ">":
      return left > right;
    case "<":
      return left < right;
    case ">=":
      return left >= right;
    case "<=":
      return left <= right;
  }
}
