"use client";

import { useEffect, useState } from "react";

/** The current time, updated now and then so that "in 5m" stays true. */
export function useNow(everyMillis = 20_000): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), everyMillis);
    return () => clearInterval(timer);
  }, [everyMillis]);
  return now;
}
