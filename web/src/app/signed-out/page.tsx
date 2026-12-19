import type { Metadata } from "next";
import { buttonVariants } from "@/components/ui/button";

export const metadata: Metadata = { title: "Signed out" };

export default function SignedOut() {
  return (
    <>
      <h1 className="text-xl font-semibold">You are signed out</h1>
      <p className="mt-1 mb-4 text-muted-foreground">This only ends the session in this browser.</p>
      <a href="/auth/login?return=%2Fui%2F" className={buttonVariants()}>
        Sign in
      </a>
    </>
  );
}
