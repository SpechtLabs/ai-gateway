"use client";

import { Check, CircleX } from "lucide-react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { PageHeader } from "@/components/states";
import { buttonVariants } from "@/components/ui/button";
import { Id } from "@/components/values";
import { useApi } from "@/lib/api/hooks";
import type { ToolServerList } from "@/lib/api/types.gen";
import { connectHref, ending } from "@/lib/tools";
import { cn } from "@/lib/utils";

/** Where the browser lands after a server's sign-in page: how it went, and what to do now. */
export function ToolConnectedView() {
  const params = useSearchParams();
  const key = params.get("server");
  const detail = params.get("detail");
  // The name is nicer than the key, and the page doesn't wait for it.
  const servers = useApi<ToolServerList>(key && "/api/v1/mcp/servers");
  const name = servers.data?.items.find((item) => item.key === key)?.title ?? key ?? undefined;
  const { outcome, title, body, again } = ending(params.get("result"), name);
  const good = outcome === "connected";
  const Icon = good ? Check : CircleX;

  return (
    <>
      <PageHeader
        back={{ href: "/tools", label: "Tools" }}
        title={
          <span className="flex items-start gap-3">
            <Icon aria-hidden className={cn("mt-1 size-8 shrink-0", good ? "text-good" : "text-critical")} />
            {title}
          </span>
        }
        lead={body}
      />
      {!good && detail && (
        <p className="max-w-prose">
          <span className="text-muted-foreground">What the gateway noted: </span>
          <Id value={detail} what="the note" />
        </p>
      )}
      <div className="flex flex-wrap items-center gap-2">
        {again && key && (
          <Link href={connectHref(key)} className={cn(buttonVariants())}>
            Start again
          </Link>
        )}
        <Link href="/tools" className={cn(buttonVariants({ variant: "outline" }))}>
          See your tools
        </Link>
      </div>
    </>
  );
}
