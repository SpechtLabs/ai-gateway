import type { Metadata } from "next";
import { PageHeader } from "@/components/states";
import { buttonVariants } from "@/components/ui/button";
import { signInHref } from "@/lib/address";
import { basePath } from "@/lib/navigation";

export const metadata: Metadata = { title: "Signed out" };

export default function SignedOut() {
  return (
    <div className="flex flex-col items-start gap-6">
      <PageHeader
        title="You are signed out"
        description="That ended the session in this browser. Claude Code, Codex and other tools on your computer stay signed in until you run aigw logout."
      />
      <a href={signInHref(`${basePath}/`)} className={buttonVariants()}>
        Sign in again
      </a>
    </div>
  );
}
