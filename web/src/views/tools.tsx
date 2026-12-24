"use client";

import { Check, CircleOff, TriangleAlert } from "lucide-react";
import Link from "next/link";
import { useState } from "react";
import { ActionDialog } from "@/components/action-dialog";
import { CopyButton } from "@/components/copy";
import { Segmented } from "@/components/segmented";
import { useMe } from "@/components/session-context";
import { Empty, ErrorNote, PageHeader, Result } from "@/components/states";
import { ToolStatus } from "@/components/tool-status";
import { Button } from "@/components/ui/button";
import { Moment } from "@/components/values";
import { ApiError, mutate } from "@/lib/api/client";
import { type Loaded, useApi } from "@/lib/api/hooks";
import type { ToolConnectionEnd, ToolConnectionStart, ToolServer, ToolServerList, ToolStop } from "@/lib/api/types.gen";
import { reviewHref } from "@/lib/tool-review";
import { connectionPath, lead, sorted, statusOf } from "@/lib/tools";
import { useUrlState } from "@/lib/url-state";
import { useNow } from "@/lib/use-now";
import { ToolCalls } from "@/views/tool-calls";
import { ToolControlView } from "@/views/tool-control";
import { Programs, usePrograms } from "@/views/tool-programs";

type View = "servers" | "programs" | "calls" | "admin";

/**
 * Programs are listed only where they can sign in by themselves, and
 * viewers and admins also get the switches that end access.
 */
function viewsFor(programs: boolean, canView: boolean): { value: View; label: string }[] {
  const all: { value: View; label: string; shown: boolean }[] = [
    { value: "servers", label: "Servers", shown: true },
    { value: "programs", label: "Programs", shown: programs },
    { value: "calls", label: "Calls", shown: true },
    { value: "admin", label: "Stop access", shown: canView },
  ];
  return all.filter(({ shown }) => shown).map(({ value, label }) => ({ value, label }));
}

const descriptions: Record<View, string> = {
  servers:
    "MCP servers your coding agent reaches through the gateway. Some want to know who you are: you sign in to them once, here, and the gateway keeps that sign-in for your requests alone.",
  programs:
    "Coding agents and editors that signed in to a server by themselves. Each one asked you first, on a page of the gateway, and can use one server in your name until you remove it here or its time is over.",
  calls:
    "Every call of a tool that went through the gateway, and every call it refused. The gateway keeps who called what and what it decided. It never keeps what a call said or what came back.",
  admin:
    "For when something has to stop now: one session, one person at a server, one server, or all of MCP. Each switch is in effect on every replica within 2 seconds, and the audit log names who pulled it.",
};

/** What a disconnect did, for the notice above the list. */
interface Ended {
  title: string;
  end: ToolConnectionEnd;
}

export function ToolsView() {
  const now = useNow();
  const { canView } = useMe();
  const servers = useApi<ToolServerList>("/api/v1/mcp/servers");
  const [ended, setEnded] = useState<Ended>();
  const items = servers.data?.items;
  const [show, setShow] = useUrlState("show", "servers");
  const programs = usePrograms();
  const options = viewsFor(Boolean(programs.data?.enabled), canView);
  const view: View = options.find(({ value }) => value === show)?.value ?? "servers";
  const off = view === "servers" ? items?.find((server) => server.off)?.off : undefined;
  const everything = Boolean(off) && Boolean(items?.every((server) => server.off));

  return (
    <>
      <PageHeader
        title="Tools"
        lead={view === "servers" && items?.length ? lead(items) : undefined}
        description={descriptions[view]}
      />
      {/* The page stacks its parts at full width, and the choice is only as wide as its words. */}
      <div>
        <Segmented label="What to show" value={view} options={options} onChange={setShow} />
      </div>
      {view === "programs" && <Programs programs={programs} now={now} />}
      {view === "calls" && <ToolCalls servers={items ?? []} now={now} />}
      {view === "admin" && <ToolControlView now={now} />}
      {view === "servers" && everything && off && <OffNote stop={off} now={now} />}
      {view === "servers" && ended && <EndedNote ended={ended} />}
      {view === "servers" && (
        <Servers servers={servers} now={now} canView={canView} quiet={everything} onEnded={setEnded} />
      )}
    </>
  );
}

function Servers({
  servers,
  now,
  canView,
  quiet,
  onEnded,
}: {
  servers: Loaded<ToolServerList>;
  quiet: boolean;
  now: number;
  canView: boolean;
  onEnded: (ended: Ended) => void;
}) {
  return (
    <Result from={servers} rows={6}>
      {({ items, address }) =>
        items.length ? (
          <>
            <ul className="border-t-2 border-foreground">
              {sorted(items).map((server) => (
                <ServerRow
                  key={server.key}
                  server={server}
                  now={now}
                  canView={canView}
                  quiet={quiet}
                  onEnded={(end) => {
                    onEnded({ title: server.title, end });
                    servers.reload();
                  }}
                />
              ))}
            </ul>
            {address && <InYourAgent address={address} several={items.length > 1} />}
          </>
        ) : (
          <Empty title="No server is set up for you yet">
            An admin adds MCP servers to the gateway and says which groups may use them. Ask one if you miss a server.
          </Empty>
        )
      }
    </Result>
  );
}

/**
 * How the servers get into a coding agent. It comes after the list: the
 * command does it for most people, and the address is for the few who
 * set an agent up by hand.
 */
function InYourAgent({ address, several }: { address: string; several: boolean }) {
  return (
    <section aria-labelledby="in-your-agent" className="max-w-prose">
      <h2 id="in-your-agent" className="text-xl leading-tight font-bold">
        Get them into your coding agent
      </h2>
      <p className="mt-1 text-pretty">
        Run <code className="font-mono text-sm">aigw setup</code>. It adds {several ? "each server" : "the server"}{" "}
        above to Claude Code, Codex and OpenCode, and takes away one you no longer have. The{" "}
        <Link href="/connect" className="link">
          Connect page
        </Link>{" "}
        has the rest.
      </p>
      <p className="mt-3 text-pretty text-muted-foreground">
        For an agent you set up by hand, this one address has the tools of all your servers. Each tool carries the name
        of its server in front, such as <span className="font-mono text-sm">docs_search</span>.
      </p>
      <p className="mt-2 flex min-w-0 items-center gap-1">
        <span className="truncate font-mono text-sm">{address}</span>
        <CopyButton text={address} what="the address of all your servers" />
      </p>
    </section>
  );
}

/** Says that nothing here works at the moment, and that the person can't fix it. */
function OffNote({ stop, now }: { stop: ToolStop; now: number }) {
  return (
    <div
      role="status"
      className="grid max-w-3xl grid-cols-[auto_minmax(0,1fr)] gap-x-3 rounded-sm bg-critical-wash p-4"
    >
      <CircleOff aria-hidden className="mt-0.5 size-5 text-critical" />
      <div>
        <p className="font-bold">An administrator switched the MCP servers off</p>
        <p className="text-pretty">
          Since <Moment time={stop.at} now={now} />
          {stop.reason ? <>: “{stop.reason}”</> : "."} Your coding agent gets this answer in place of the tools. Nothing
          is wrong with your sign-ins, and there is nothing for you to do: the servers come back when an administrator
          switches them on.
        </p>
      </div>
    </div>
  );
}

/**
 * Says what a disconnect did, and above all what it didn't do. It stays
 * until the page is left: a toast would be gone before it was read.
 */
function EndedNote({ ended: { title, end } }: { ended: Ended }) {
  const Icon = end.revoked ? Check : TriangleAlert;
  return (
    <div
      role="status"
      className={`grid max-w-3xl grid-cols-[auto_minmax(0,1fr)] gap-x-3 rounded-sm p-4 ${end.revoked ? "bg-good-wash" : "bg-warning-wash"}`}
    >
      <Icon aria-hidden className={`mt-0.5 size-5 ${end.revoked ? "text-good" : "text-warning"}`} />
      <div>
        <p className="font-bold">{title} is disconnected</p>
        {end.revoked ? (
          <p>
            The gateway deleted your sign-in, and {title} confirmed that it no longer accepts it. Your coding agent
            can't use {title} as you until you connect again.
          </p>
        ) : (
          <p>
            The gateway deleted your sign-in, so your coding agent can't use {title} as you. {title} offers no way to
            take the permission back from here: it still lists the gateway among the apps you allowed. Remove it in your
            account settings at {title} if you want it gone there too.
          </p>
        )}
      </div>
    </div>
  );
}

function ServerRow({
  server,
  now,
  canView,
  quiet,
  onEnded,
}: {
  server: ToolServer;
  /** True if the notice above the list already says why the server is off. */
  quiet: boolean;
  now: number;
  canView: boolean;
  onEnded: (end: ToolConnectionEnd) => void;
}) {
  const status = statusOf(server);
  const [error, setError] = useState<ApiError>();
  return (
    <li className="grid gap-x-8 gap-y-3 border-b py-5 md:grid-cols-[minmax(0,1fr)_auto] md:items-start">
      <div className="min-w-0">
        <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
          <h2 className="text-xl leading-tight font-bold">{server.title}</h2>
          <ToolStatus server={server} />
        </div>
        {server.description && <p className="mt-1 max-w-prose text-pretty">{server.description}</p>}
        {server.off && !quiet && (
          <p className="mt-1 max-w-prose text-pretty">
            An administrator switched it off <Moment time={server.off.at} now={now} />
            {server.off.reason ? <>: “{server.off.reason}”</> : "."} Your coding agent can't use it until it is on
            again.
          </p>
        )}
        <p className="mt-1 max-w-prose text-pretty text-muted-foreground">
          <Standing server={server} now={now} />
        </p>
        <p className="mt-1 max-w-prose text-pretty text-muted-foreground">
          <Offer server={server} canView={canView} />
        </p>
        <p className="mt-2 flex min-w-0 items-center gap-1">
          <span className="truncate font-mono text-sm">{server.url}</span>
          <CopyButton text={server.url} what={`the address of ${server.title}`} />
        </p>
      </div>
      <div className="flex flex-wrap items-center gap-2 md:justify-end">
        {status === "not_connected" && <ConnectButton server={server} label="Connect" primary onError={setError} />}
        {status === "expired" && <ConnectButton server={server} label="Connect again" primary onError={setError} />}
        {status === "connected" && <ConnectButton server={server} label="Sign in again" onError={setError} />}
        {(status === "connected" || status === "expired") && (
          <ActionDialog
            trigger="Disconnect"
            title={`Disconnect ${server.title}`}
            action={`Disconnect ${server.title}`}
            danger
            run={async () => onEnded(await mutate<ToolConnectionEnd>("DELETE", connectionPath(server.key)))}
            onDone={() => setError(undefined)}
          >
            {status === "expired" ? (
              <p>
                {server.title} already stopped accepting your sign-in. The gateway deletes what it still keeps of it.
              </p>
            ) : (
              <p>
                The gateway deletes the sign-in it keeps for you at once, and asks {server.title} to stop accepting it.
                After that your coding agent can't use {server.title} as you, in any session.
              </p>
            )}
            <p>You can connect again whenever you like.</p>
          </ActionDialog>
        )}
      </div>
      {error && (
        <div className="md:col-span-2">
          <ErrorNote error={error} />
        </div>
      )}
    </li>
  );
}

/** One line on which of the server's tools people get, and for those who decide, what waits. */
function Offer({ server, canView }: { server: ToolServer; canView: boolean }) {
  return (
    <>
      <Tools server={server} canView={canView} />
      {server.callsPerMinute ? (
        <> You can call them {server.callsPerMinute.toLocaleString("en-US")} times a minute.</>
      ) : null}
    </>
  );
}

function Tools({ server, canView }: { server: ToolServer; canView: boolean }) {
  if (server.tools !== "pinned") {
    return <>You get whatever tools {server.title} lists at the moment.</>;
  }
  const approved = server.toolCount ?? 0;
  const waiting = canView ? (server.waiting ?? 0) : 0;
  return (
    <>
      {approved === 0
        ? "No tool is approved yet, so your coding agent finds none here."
        : `${approved === 1 ? "1 tool is" : `${approved} tools are`} approved for use.`}{" "}
      {waiting > 0 && (
        <span className="font-semibold text-warning">
          {waiting === 1 ? "1 waits" : `${waiting} wait`} for a decision.{" "}
        </span>
      )}
      {canView ? (
        <Link href={reviewHref(server.key)} className="link text-foreground">
          {waiting > 0 ? "Review them" : "See the tools"}
        </Link>
      ) : (
        approved === 0 && "An admin approves them."
      )}
    </>
  );
}

/** One line on what the gateway holds for the person at this server. */
function Standing({ server, now }: { server: ToolServer; now: number }) {
  switch (statusOf(server)) {
    case "expired":
      return (
        <>
          {server.title} stopped accepting the sign-in you gave the gateway
          {server.connectedAt && (
            <>
              {" "}
              on <Moment time={server.connectedAt} now={now} />
            </>
          )}
          . Until you connect again, your coding agent gets a link to this page in place of the tools.
        </>
      );
    case "not_connected":
      return <>Your coding agent sees one tool here, which tells it to send you to this page.</>;
    case "connected":
      return (
        <>
          {server.connectedAt && (
            <>
              You connected <Moment time={server.connectedAt} now={now} />.{" "}
            </>
          )}
          {server.scopes?.length ? (
            <>
              You allowed: <span className="font-mono text-sm text-foreground">{server.scopes.join(", ")}</span>
            </>
          ) : (
            <>The gateway asked for no permission beyond the sign-in.</>
          )}
        </>
      );
    default:
      return <>Nothing to do: nobody signs in to this server themselves.</>;
  }
}

/**
 * Asks the gateway for the server's sign-in page and goes there. The page
 * belongs to the server, so the browser leaves the gateway.
 */
export function ConnectButton({
  server,
  label,
  primary = false,
  onError,
}: {
  server: ToolServer;
  label: string;
  primary?: boolean;
  onError: (error?: ApiError) => void;
}) {
  const [busy, setBusy] = useState(false);
  return (
    <Button
      variant={primary ? "default" : "outline"}
      size={primary ? "default" : "sm"}
      disabled={busy}
      onClick={async () => {
        setBusy(true);
        onError(undefined);
        try {
          const { url } = await mutate<ToolConnectionStart>("POST", connectionPath(server.key));
          // The button stays busy: the page is about to go away.
          window.location.assign(url);
        } catch (cause) {
          setBusy(false);
          onError(
            cause instanceof ApiError ? cause : new ApiError(0, "The sign-in could not be started.", ["Try again."]),
          );
        }
      }}
    >
      {busy ? `Opening ${server.title}` : label}
    </Button>
  );
}
