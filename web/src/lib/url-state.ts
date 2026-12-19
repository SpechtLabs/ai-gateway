"use client";

import { useSearchParams } from "next/navigation";
import { useCallback } from "react";

/**
 * Keeps a setting in the address, so that a view can be shared and the back
 * button works. The default is left out of the address.
 */
export function useUrlState(name: string, fallback = ""): [string, (value: string) => void] {
  const value = useSearchParams().get(name) ?? fallback;
  const setValue = useCallback(
    (next: string) => {
      const params = new URLSearchParams(window.location.search);
      if (next === fallback) params.delete(name);
      else params.set(name, next);
      const search = params.toString();
      const target = window.location.pathname + (search ? `?${search}` : "");
      // Next.js picks this up without loading the page again.
      if (target !== window.location.pathname + window.location.search) window.history.pushState(null, "", target);
    },
    [name, fallback],
  );
  return [value, setValue];
}

export const ranges = [
  { value: "1", label: "Today" },
  { value: "7", label: "7 days" },
  { value: "30", label: "30 days" },
  { value: "90", label: "90 days" },
] as const;

export interface Range {
  days: number;
  from: string;
  to: string;
}

/** The same length of time right before a range. */
export function earlier(range: Range): Range {
  const from = Date.parse(range.from);
  return { days: range.days, from: new Date(from - range.days * 86_400_000).toISOString(), to: range.from };
}

/** Whole UTC days up to the end of today, like the days in the summary. */
export function rangeOf(value: string, now: number): Range {
  const days = ranges.some((range) => range.value === value) ? Number(value) : 30;
  const tomorrow = (Math.floor(now / 86_400_000) + 1) * 86_400_000;
  return {
    days,
    from: new Date(tomorrow - days * 86_400_000).toISOString(),
    to: new Date(tomorrow).toISOString(),
  };
}
