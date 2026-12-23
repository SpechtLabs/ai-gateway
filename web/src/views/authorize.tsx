"use client";

import { ShieldAlert, TriangleAlert } from "lucide-react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { type ReactNode, useState } from "react";
import { useMe } from "@/components/session-context";
import { Empty, ErrorNote, Loading, PageHeader } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Id } from "@/components/values";
import { ApiError, mutate } from "@/lib/api/client";
import { useApi } from "@/lib/api/hooks";
import type { ClientAuthorization, ClientRedirect } from "@/lib/api/types.gen";
import { authorizationPath, destination, lasting, leavesComputer, vouching } from "@/lib/tool-clients";

/**
 * Where a program sends the browser when it wants to use an MCP server in
 * somebody's name. The person didn't press a button of ours to get here,
 * so the page says who asks, what they get and where the answer goes, and
 * no button is chosen for them.
 */
export function AuthorizeView() {
  const id = useSearchParams().get("request");
  const asked = useApi<ClientAuthorization>(id && authorizationPath(id));

  if (!id) {
    return (
      <Empty title="This link names no request">
        A program that wants to sign in sends you here by itself. There is nothing to do on this page without one.
      </Empty>
    );
  }
  if (asked.error?.status === 404) return <RanOut />;
  if (asked.error) return <ErrorNote error={asked.error} retry={asked.reload} />;
  if (!asked.data) return <Loading rows={5} label="Loading what the program asks for" />;
  if (asked.data.problem) return <Refused problem={asked.data.problem} />;
  return <Ask asked={asked.data} />;
}

function RanOut() {
  return (
    <>
      <PageHeader
        title="This request is over"
        lead="It was answered already, or it waited longer than ten minutes. Nothing was allowed."
      />
      <p className="max-w-prose text-pretty">
        If you still want the program to sign in, go back to it and start again. You can close this tab.
      </p>
    </>
  );
}

/** A request the gateway won't put to anybody. The browser is not sent anywhere. */
function Refused({ problem }: { problem: string }) {
  return (
    <>
      <PageHeader
        title={
          <span className="flex items-start gap-3">
            <ShieldAlert aria-hidden className="mt-1 size-8 shrink-0 text-critical" />
            The gateway stopped this sign-in
          </span>
        }
        lead="Nothing was allowed, and nothing was sent to the program."
      />
      <div className="max-w-prose space-y-3 text-pretty">
        <p>{problem}</p>
        <p>
          If you started this from a program you trust, tell an administrator what it said above: the program's setup
          needs a fix. If a link brought you here, somebody may have tried to get access in your name. Close this tab.
        </p>
      </div>
    </>
  );
}

function Fact({ name, children }: { name: string; children: ReactNode }) {
  return (
    <div className="grid gap-x-8 gap-y-1 border-b py-4 sm:grid-cols-[11rem_minmax(0,1fr)]">
      <dt className="font-bold">{name}</dt>
      <dd className="min-w-0 max-w-prose space-y-1 text-pretty">{children}</dd>
    </div>
  );
}

function Ask({ asked }: { asked: ClientAuthorization }) {
  const me = useMe();
  const [busy, setBusy] = useState<"allow" | "deny">();
  const [sent, setSent] = useState<boolean>();
  const [error, setError] = useState<ApiError>();
  const program = asked.client || "This program";
  const server = asked.serverTitle || asked.server || "the server";
  const vouched = vouching(asked);

  const answer = async (allow: boolean) => {
    setBusy(allow ? "allow" : "deny");
    setError(undefined);
    try {
      const { redirect } = await mutate<ClientRedirect>("POST", authorizationPath(asked.id), { allow });
      setSent(allow);
      window.location.assign(redirect);
    } catch (cause) {
      if (!(cause instanceof ApiError)) throw cause;
      setError(cause);
      setBusy(undefined);
    }
  };

  if (sent !== undefined) {
    return (
      <PageHeader
        title={sent ? `You allowed ${program} to use ${server}` : `You turned ${program} down`}
        lead={`Your answer is on its way to ${program}. If this page stays, the program has it already, and you can close the tab.`}
      />
    );
  }

  if (!asked.allowed) {
    return (
      <>
        <PageHeader
          title={`You can't let ${program} use ${server}`}
          lead={`Your groups don't include ${server}, so a program can't use it in your name either.`}
        />
        <p className="max-w-prose text-pretty">
          An administrator decides which groups may use a server. <Link href="/tools">Your tools</Link> lists the ones
          you can use.
        </p>
        <div>
          <Button variant="outline" disabled={Boolean(busy)} onClick={() => answer(false)}>
            Tell {program} and go back
          </Button>
        </div>
        {error && <ErrorNote error={error} />}
      </>
    );
  }

  return (
    <>
      <PageHeader
        title={`Let ${program} use ${server} as you?`}
        lead={`You are signed in as ${me.data?.name || me.data?.user || "yourself"}.`}
      />
      {!vouched.trusted && (
        <div
          role="note"
          className="grid max-w-3xl grid-cols-[auto_minmax(0,1fr)] gap-x-3 rounded-sm bg-warning-wash p-4"
        >
          <TriangleAlert aria-hidden className="mt-0.5 size-5 text-warning" />
          <div>
            <p className="font-bold">Nobody checked who made this program</p>
            <p>
              It picked the name “{program}” itself, and any program can pick any name. Allow it only if you started
              this sign-in yourself a moment ago, in a program on this computer.
            </p>
          </div>
        </div>
      )}
      <dl className="max-w-3xl border-t-2 border-foreground">
        <Fact name="Who asks">
          <p>{program}</p>
          <p className="text-muted-foreground">{vouched.text}</p>
          {asked.clientId && (
            <p className="flex min-w-0 flex-wrap items-center gap-x-1 text-muted-foreground">
              It calls itself <Id value={asked.clientId} what="the program's ID" />
            </p>
          )}
        </Fact>
        <Fact name="What it gets">
          <p>
            It can call the tools of {server} through the gateway, in your name. Your access rules apply, and every call
            is in your list of calls.
          </p>
          <p className="text-muted-foreground">
            It gets no password and no sign-in of yours at {server} itself, and no other server.
          </p>
        </Fact>
        <Fact name="Where your answer goes">
          <p>{destination(asked.redirectTo)}</p>
          {leavesComputer(asked.redirectTo) && (
            <p className="text-muted-foreground">Go on only if you expect {program} to run on that website.</p>
          )}
        </Fact>
        <Fact name="How long">
          <p>
            {lasting(asked)}. After that it asks again. You can take it back at any time under{" "}
            <Link href="/tools">Tools</Link>.
          </p>
        </Fact>
      </dl>
      <div className="flex flex-wrap items-center gap-2">
        <Button disabled={Boolean(busy)} onClick={() => answer(true)}>
          {busy === "allow" ? "Allowing" : `Allow ${program}`}
        </Button>
        <Button variant="outline" disabled={Boolean(busy)} onClick={() => answer(false)}>
          {busy === "deny" ? "Turning down" : "Don't allow"}
        </Button>
      </div>
      <p className="max-w-prose text-pretty text-muted-foreground">
        Didn't start this? Choose “Don't allow”, or close the tab: the request ends by itself in ten minutes.
      </p>
      {error && <ErrorNote error={error} />}
    </>
  );
}
