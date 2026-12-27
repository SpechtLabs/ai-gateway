"use client";

import { useRouter } from "next/navigation";
import { useEffect } from "react";

/** Requests had a page of their own here. Links to it lead to the same list on the Sessions page. */
export default function Page() {
  const router = useRouter();

  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    if (params.get("show") !== "refused") params.set("show", "requests");
    router.replace(`/sessions?${params.toString()}`);
  }, [router]);

  return null;
}
