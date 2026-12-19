import { arrayFields } from "./types.gen.ts";

/** What the server said went wrong, and what to do about it. */
export class ApiError extends Error {
  readonly status: number;
  readonly advice: string[];

  constructor(status: number, message: string, advice: string[]) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.advice = advice;
  }
}

/** Reads JSON. Go writes an empty list as null, which becomes [] here. */
export function parseJSON(text: string): unknown {
  return JSON.parse(text, (key, value) => (value === null && arrayFields.has(key) ? [] : value));
}

export async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  let response: Response;
  try {
    response = await fetch(path, { credentials: "same-origin", cache: "no-store", ...init });
  } catch (cause) {
    if (init.signal?.aborted) throw cause;
    throw new ApiError(0, "The gateway can't be reached.", ["Check your network connection or VPN, then try again."]);
  }

  if (response.status === 401) {
    const here = window.location.pathname + window.location.search;
    window.location.assign(`/auth/login?return=${encodeURIComponent(here)}`);
    // The page is about to go away, so don't show an error before that.
    return new Promise(() => {});
  }

  const text = await response.text();
  if (response.ok) return (text ? parseJSON(text) : undefined) as T;

  try {
    const { message, advice } = JSON.parse(text);
    if (typeof message === "string") throw new ApiError(response.status, message, Array.isArray(advice) ? advice : []);
  } catch (cause) {
    if (cause instanceof ApiError) throw cause;
  }
  throw new ApiError(response.status, `The gateway answered with status ${response.status}.`, [
    "Try again. If it keeps failing, look at the gateway's log.",
  ]);
}

/** Changes something. The header proves that our own page sent it. */
export function mutate<T>(method: "POST" | "DELETE", path: string, body?: unknown): Promise<T> {
  return request<T>(path, {
    method,
    headers: { "X-Aigw-Csrf": "1", ...(body === undefined ? {} : { "Content-Type": "application/json" }) },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
}

/** Builds a path with the parameters that have a value. */
export function withParams(path: string, params: Record<string, string | number | undefined>): string {
  const search = new URLSearchParams();
  for (const [name, value] of Object.entries(params)) {
    if (value !== undefined && value !== "") search.set(name, String(value));
  }
  const text = search.toString();
  return text ? `${path}?${text}` : path;
}
