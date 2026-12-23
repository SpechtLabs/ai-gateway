"use client";

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useState } from "react";
import { useMe } from "@/components/session-context";
import { Empty, ErrorNote, PageHeader, Result } from "@/components/states";
import { buttonVariants } from "@/components/ui/button";
import type { ApiError } from "@/lib/api/client";
import { useApi } from "@/lib/api/hooks";
import type { ToolServer, ToolServerList } from "@/lib/api/types.gen";
import { statusOf } from "@/lib/tools";
import { cn } from "@/lib/utils";
import { ConnectButton } from "@/views/tools";

const back = { href: "/tools", label: "Tools" };

/**
 * The page a link from a coding agent leads to. It asks before it sends the
 * person on, because they didn't press a button of ours to get here: someone
 * else could have sent the link.
 */
export function ToolConnectView() {
  const key = useSearchParams().get("server");
  const servers = useApi<ToolServerList>(key && "/api/v1/mcp/servers");

  if (!key) {
    return (
      <Empty title="This link names no server">
        Pick one from <Link href="/tools">your tools</Link>.
      </Empty>
    );
  }
  if (!servers.data) {
    return (
      <>
        <PageHeader back={back} title="Connect" />
        <Result from={servers} rows={4}>
          {() => null}
        </Result>
      </>
    );
  }

  const server = servers.data.items.find((item) => item.key === key);
  if (!server) {
    return (
      <>
        <PageHeader back={back} title="No such server" />
        <Empty title={`There is no server "${key}" that you can use`}>
          It may have been removed, or your groups may not include it. <Link href="/tools">Your tools</Link> lists what
          you can use.
        </Empty>
      </>
    );
  }
  return <Ask server={server} />;
}

const outline = cn(buttonVariants({ variant: "outline" }));

function Ask({ server }: { server: ToolServer }) {
  const me = useMe();
  const [error, setError] = useState<ApiError>();
  const status = statusOf(server);

  if (status === "ready") {
    return (
      <>
        <PageHeader back={back} title={`${server.title} needs no sign-in`} lead="It is ready to use." />
        <Link href="/tools" className={outline}>
          See your tools
        </Link>
      </>
    );
  }

  const connected = status === "connected";
  return (
    <>
      <PageHeader
        back={back}
        title={connected ? `${server.title} is already connected` : `Connect ${server.title}`}
        lead={
          connected
            ? "Your coding agent can use it as you. There is nothing to do."
            : `Let the gateway use ${server.title} as you, for your own requests.`
        }
      />
      <div className="max-w-prose space-y-3 text-pretty">
        {!connected && (
          <>
            <p>
              The next page belongs to {server.title}. It asks you to sign in there and to allow the gateway. What{" "}
              {server.title} hands back is kept encrypted, and only requests you send yourself use it.
            </p>
            <p>You can take it back at any time under Tools.</p>
          </>
        )}
        <p className="text-muted-foreground">
          You are signed in to the gateway as {me.data?.name || me.data?.user || "yourself"}. Only go on if you asked
          for this, for example because your coding agent showed you the link.
        </p>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <ConnectButton
          server={server}
          label={connected ? "Sign in again" : `Continue to ${server.title}`}
          primary={!connected}
          onError={setError}
        />
        <Link href="/tools" className={outline}>
          {connected ? "Keep it as it is" : "Not now"}
        </Link>
      </div>
      {error && <ErrorNote error={error} />}
    </>
  );
}
