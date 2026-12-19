import type { Model, ModelPrice } from "@/lib/api/types.gen";

/** Dollars per million tokens, without zeros nobody needs: $5, $0.50, $0.075. */
export function rate(dollars: number): string {
  if (dollars === 0) return "$0";
  const digits = dollars >= 1 ? (Number.isInteger(dollars) ? 0 : 2) : dollars >= 0.1 ? 2 : 3;
  return `$${dollars.toFixed(digits)}`;
}

export type Availability = "open" | "locked" | "degraded" | "down";

/** Whether a request to the model would work right now. */
export function availability(model: Model, now: number): Availability {
  if (!model.allowed) return "locked";
  const route = model.route ?? [];
  const skipped = route.filter(({ skippedUntil }) => skippedUntil && Date.parse(skippedUntil) > now).length;
  if (route.length > 0 && skipped === route.length) return "down";
  return skipped > 0 ? "degraded" : "open";
}

export function matches(model: Model, text: string): boolean {
  const wanted = text.trim().toLowerCase();
  if (!wanted) return true;
  const fields = [model.name, model.displayName, model.vendor, model.description, ...(model.aliases ?? [])];
  return wanted.split(/\s+/).every((word) => fields.some((field) => field?.toLowerCase().includes(word)));
}

export const otherVendor = "Other";

/** Groups models by who made them, biggest group first. Routers come last. */
export function byVendor(models: Model[]): { vendor: string; models: Model[] }[] {
  const groups = new Map<string, Model[]>();
  for (const model of models) {
    const vendor = model.auto ? "Routers" : model.vendor || otherVendor;
    groups.set(vendor, [...(groups.get(vendor) ?? []), model]);
  }
  const last = (vendor: string) => (vendor === "Routers" ? 2 : vendor === otherVendor ? 1 : 0);
  return [...groups.entries()]
    .map(([vendor, list]) => ({ vendor, models: list }))
    .sort(
      (left, right) =>
        last(left.vendor) - last(right.vendor) ||
        right.models.length - left.models.length ||
        left.vendor.localeCompare(right.vendor),
    );
}

/** What one request costs in dollars. Cached input is billed at its own rate. */
export function requestCost(price: ModelPrice, input: number, output: number, cached = 0): number {
  if (price.free) return 0;
  // The highest tier whose threshold the whole input passes sets every rate.
  const tier = [...(price.tiers ?? [])]
    .sort((left, right) => right.aboveInputTokens - left.aboveInputTokens)
    .find(({ aboveInputTokens }) => input + cached > aboveInputTokens);
  const rates = tier ?? price;
  return (input * rates.input + cached * rates.cacheRead + output * rates.output) / 1_000_000;
}

export const formatNames: Record<string, { label: string; path: string; about: string }> = {
  messages: {
    label: "Messages",
    path: "/v1/messages",
    about: "Anthropic's format, for Claude Code and the Anthropic SDKs",
  },
  responses: {
    label: "Responses",
    path: "/v1/responses",
    about: "OpenAI's current format, for Codex and the OpenAI SDKs",
  },
  chat: {
    label: "Chat completions",
    path: "/v1/chat/completions",
    about: "OpenAI's older format, for everything else",
  },
};
