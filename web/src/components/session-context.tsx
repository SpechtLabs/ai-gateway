"use client";

import { createContext, type ReactNode, useContext, useEffect, useState } from "react";
import { type ApiError, accountRefused } from "@/lib/api/client";
import { type Loaded, useApi } from "@/lib/api/hooks";
import type { Me } from "@/lib/api/types.gen";
import { useUrlState } from "@/lib/url-state";

const MeContext = createContext<Loaded<Me>>({ loading: true, reload: () => {} });

export function MeProvider({ children }: { children: ReactNode }) {
  const me = useApi<Me>("/api/v1/me");
  // An account can be turned off while a page is open. Whichever request hears of it first says so here.
  const [refused, setRefused] = useState<ApiError>();
  useEffect(() => {
    const hear = (event: Event) => setRefused((event as CustomEvent<ApiError>).detail);
    window.addEventListener(accountRefused, hear);
    return () => window.removeEventListener(accountRefused, hear);
  }, []);
  return <MeContext value={refused ? { ...me, error: refused } : me}>{children}</MeContext>;
}

export function useMe(): Loaded<Me> & { canView: boolean; isAdmin: boolean } {
  const me = useContext(MeContext);
  const role = me.data?.role;
  return { ...me, canView: role === "viewer" || role === "admin", isAdmin: role === "admin" };
}

/** Whose usage a page shows. Only viewers and admins can choose. */
export function useScope(): { everyone: boolean; param?: "me"; setEveryone: (everyone: boolean) => void } {
  const { canView } = useMe();
  const [scope, setScope] = useUrlState("scope", "me");
  const everyone = canView && scope === "all";
  return { everyone, param: everyone ? undefined : "me", setEveryone: (all) => setScope(all ? "all" : "me") };
}
