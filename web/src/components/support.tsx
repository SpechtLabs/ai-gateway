"use client";

import type { ReactNode } from "react";
import { useMe } from "@/components/session-context";

/**
 * Whom to ask, as a link, when the gateway's configuration names somebody.
 * Without a contact it says `otherwise`, which keeps the sentence whole.
 */
export function Support({ otherwise }: { otherwise: ReactNode }) {
  const support = useMe().data?.support;
  if (!support) return otherwise;
  // A page opens beside this one. A mail address or a chat link is for the system to open.
  const page = /^https?:/.test(support.url);
  return (
    <a href={support.url} className="link font-semibold" {...(page ? { target: "_blank", rel: "noreferrer" } : {})}>
      {support.name}
    </a>
  );
}
