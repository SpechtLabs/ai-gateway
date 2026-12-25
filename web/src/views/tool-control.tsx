"use client";

import { Check, ChevronRight, CircleOff, Power, TriangleAlert } from "lucide-react";
import Link from "next/link";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { ActionDialog, Field } from "@/components/action-dialog";
import { useMe } from "@/components/session-context";
import { Empty, Result, Section } from "@/components/states";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Id, Moment, UserName } from "@/components/values";
import { ApiError, mutate } from "@/lib/api/client";
import { useApi } from "@/lib/api/hooks";
import type {
  ControlledServer,
  PersonConnection,
  PersonConnectionList,
  ToolControl,
  ToolDisconnection,
  ToolSession,
  ToolSessionList,
  ToolStop,
} from "@/lib/api/types.gen";
import { clientName, sessionCallsHref } from "@/lib/tool-calls";
import {
  connectionsPath,
  controlLead,
  controlPath,
  disabledPath,
  disconnectionSentences,
  disconnectionsPath,
  endingsPath,
  matchingPeople,
  offPath,
  offPhrase,
  peopleAtOnce,
  sessionSentence,
  sessionsPath,
  signedIn,
  sortedServers,
  sortedSessions,
  typedOff,
} from "@/lib/tool-control";
import { cn } from "@/lib/utils";

/** What the last change did. It stays until the next one: a toast would be gone before it was read. */
interface Outcome {
  title: string;
  lines: string[];
  /** True if part of it did not happen, and the lines say which. */
  partly?: boolean;
}

/**
 * The switches that end access to MCP servers, from wide to narrow:
 * everything, one server, one person at a server, one session. Viewers see
 * how things stand, admins change them.
 */
export function ToolControlView({ now }: { now: number }) {
  const { isAdmin } = useMe();
  // Somebody else may pull a switch in the meantime, and this page is where people look during an incident.
  const control = useApi<ToolControl>(controlPath, 15_000);
  const sessions = useApi<ToolSessionList>(sessionsPath, 15_000);
  const [outcome, setOutcome] = useState<Outcome>();
  const done = (next?: Outcome) => {
    setOutcome(next);
    control.reload();
    sessions.reload();
  };
  const titles = new Map(control.data?.servers.map(({ key, title }) => [key, title]));
  const titleOf = (key: string) => titles.get(key) ?? key;

  return (
    <Result from={control} rows={6}>
      {(state) => (
        <>
          <Everything state={state} now={now} isAdmin={isAdmin} onDone={done} />
          {outcome && <OutcomeNote outcome={outcome} />}
          <Section
            title="Servers"
            description="Switching a server off keeps everyone from it within 2 seconds and closes the requests that are open. The other servers go on."
          >
            {state.servers.length ? (
              <ul className="border-t">
                {sortedServers(state.servers).map((server) => (
                  <ServerRow
                    key={server.key}
                    server={server}
                    everythingOff={Boolean(state.off)}
                    now={now}
                    isAdmin={isAdmin}
                    onDone={done}
                  />
                ))}
              </ul>
            ) : (
              <Empty title="No server is set up">Add one under `mcp.servers` in the configuration.</Empty>
            )}
          </Section>
          <Section
            title="Sessions"
            description="Clients of an MCP revision before 2026-07-28 keep a session. These called a tool in the last 24 hours. Newer clients send every request on its own and have none: to stop one of those, disconnect the person."
          >
            <Result from={sessions} rows={3}>
              {({ items }) =>
                items.length ? (
                  <ul className="border-t">
                    {sortedSessions(items).map((session) => (
                      <SessionRow
                        key={session.session}
                        session={session}
                        title={titleOf(session.server)}
                        now={now}
                        isAdmin={isAdmin}
                        onDone={done}
                      />
                    ))}
                  </ul>
                ) : (
                  <Empty title="No session called a tool">
                    In the last 24 hours no client with a session called a tool.
                  </Empty>
                )
              }
            </Result>
          </Section>
        </>
      )}
    </Result>
  );
}

/** Who pulled a switch, when and why. */
function Pulled({ stop, now }: { stop: ToolStop; now: number }) {
  return (
    <>
      Switched off <Moment time={stop.at} now={now} />
      {stop.by && (
        <>
          {" "}
          by <UserName id={stop.by} name={stop.byName} />
        </>
      )}
      {stop.reason ? <>: “{stop.reason}”</> : "."}
    </>
  );
}

/** The state of MCP as a whole, and the switch for it. */
function Everything({
  state,
  now,
  isAdmin,
  onDone,
}: {
  state: ToolControl;
  now: number;
  isAdmin: boolean;
  onDone: (outcome?: Outcome) => void;
}) {
  const [typed, setTyped] = useState("");
  const [error, setError] = useState<ApiError>();
  const [busy, setBusy] = useState(false);

  if (state.off) {
    return (
      <div
        role="status"
        className="grid max-w-3xl grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-3 rounded-sm bg-critical-wash p-4"
      >
        <CircleOff aria-hidden className="mt-0.5 size-5 text-critical" />
        <div>
          <p className="text-lg font-bold">MCP is switched off for everyone</p>
          <p className="text-pretty">
            <Pulled stop={state.off} now={now} />
          </p>
          <p className="mt-1 text-pretty">
            Every replica refuses MCP requests with this reason and has closed the ones that were open. Models are not
            affected, and nobody lost a sign-in: switching it on puts everything back as it was.
          </p>
          {isAdmin && (
            <Button
              className="mt-3"
              disabled={busy}
              onClick={async () => {
                setBusy(true);
                setError(undefined);
                try {
                  await mutate<ToolControl>("DELETE", offPath);
                  onDone({
                    title: "MCP is on again",
                    lines: ["People reach their servers again within 2 seconds, with the sign-ins they had."],
                  });
                } catch (cause) {
                  setError(
                    cause instanceof ApiError
                      ? cause
                      : new ApiError(0, "MCP could not be switched on.", ["Try again."]),
                  );
                } finally {
                  setBusy(false);
                }
              }}
            >
              <Power aria-hidden />
              {busy ? "Switching MCP on" : "Switch MCP on"}
            </Button>
          )}
          {error && (
            <p role="alert" className="mt-3 font-semibold">
              {error.message} {error.advice.join(" ")}
            </p>
          )}
        </div>
      </div>
    );
  }

  return (
    <div className="flex flex-wrap items-start justify-between gap-x-8 gap-y-3">
      <p className="max-w-2xl text-lg text-pretty">{controlLead(state)}</p>
      {isAdmin && state.servers.length > 0 && (
        <ActionDialog
          trigger="Switch MCP off"
          title="Switch MCP off"
          action="Switch MCP off"
          danger
          ready={typedOff(typed)}
          onOpen={() => setTyped("")}
          run={(form) => mutate<ToolControl>("PUT", offPath, { reason: String(form.get("reason")).trim() })}
          // The notice that takes this place says what happened.
          onDone={() => onDone()}
        >
          <p>
            Within 2 seconds nobody reaches any MCP server through the gateway, and requests that are open are closed.
            Models keep working. Nobody loses a sign-in.
          </p>
          <p>To stop less, switch off one server below, or disconnect one person.</p>
          <Field label="Why" hint="People whose requests are refused read this. It also goes into the audit log.">
            <Textarea name="reason" required maxLength={500} />
          </Field>
          <Field label={`Type “${offPhrase}” to go on`}>
            <Input
              value={typed}
              onChange={(event) => setTyped(event.target.value)}
              autoComplete="off"
              autoCapitalize="off"
              spellCheck={false}
            />
          </Field>
        </ActionDialog>
      )}
    </div>
  );
}

function OutcomeNote({ outcome }: { outcome: Outcome }) {
  const Icon = outcome.partly ? TriangleAlert : Check;
  const note = useRef<HTMLDivElement>(null);
  // The button that was pressed may be far down the page. What it did has to be seen.
  // biome-ignore lint/correctness/useExhaustiveDependencies: a new outcome is a new note to show.
  useEffect(() => {
    note.current?.scrollIntoView({ block: "center", behavior: "auto" });
  }, [outcome]);
  return (
    <div
      ref={note}
      role="status"
      className={cn(
        "grid max-w-3xl grid-cols-[auto_minmax(0,1fr)] gap-x-3 rounded-sm p-4",
        outcome.partly ? "bg-warning-wash" : "bg-good-wash",
      )}
    >
      <Icon aria-hidden className={cn("mt-0.5 size-5", outcome.partly ? "text-warning" : "text-good")} />
      <div>
        <p className="font-bold">{outcome.title}</p>
        {outcome.lines.map((line) => (
          <p key={line} className="text-pretty">
            {line}
          </p>
        ))}
      </div>
    </div>
  );
}

function State({ off, children }: { off: boolean; children: ReactNode }) {
  return (
    <Badge variant={off ? "critical" : "good"}>
      {off ? <CircleOff aria-hidden /> : <Check aria-hidden />}
      {children}
    </Badge>
  );
}

function ServerRow({
  server,
  everythingOff,
  now,
  isAdmin,
  onDone,
}: {
  server: ControlledServer;
  everythingOff: boolean;
  now: number;
  isAdmin: boolean;
  onDone: (outcome: Outcome) => void;
}) {
  const [open, setOpen] = useState(false);
  const personal = server.signIn === "personal";
  const people = personal && server.connected > 0;
  return (
    <li className="border-b py-4">
      <div className="grid gap-x-8 gap-y-2 md:grid-cols-[minmax(0,1fr)_auto] md:items-start">
        <div className="min-w-0">
          <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
            <h3 className="text-lg leading-tight font-bold">{server.title}</h3>
            {server.disabled ? (
              <State off>Switched off</State>
            ) : everythingOff ? (
              <Badge variant="quiet" title="It answers again once MCP as a whole is on">
                Off with everything
              </Badge>
            ) : (
              <State off={false}>On</State>
            )}
          </div>
          {server.disabled && (
            <p className="mt-1 max-w-prose text-pretty">
              <Pulled stop={server.disabled} now={now} />
            </p>
          )}
          <p className="mt-1 text-muted-foreground">
            {people ? (
              <button
                type="button"
                aria-expanded={open}
                onClick={() => setOpen(!open)}
                className="-ml-1 inline-flex items-center gap-1 rounded-sm px-1 text-foreground hover:bg-muted"
              >
                <ChevronRight aria-hidden className={cn("size-4 transition-transform", open && "rotate-90")} />
                {signedIn(server)}
              </button>
            ) : (
              signedIn(server)
            )}
          </p>
        </div>
        {isAdmin && (
          <div className="flex flex-wrap items-center gap-2 md:justify-end">
            {server.disabled ? (
              <EnableButton server={server} everythingOff={everythingOff} onDone={onDone} />
            ) : (
              <DisableDialog server={server} onDone={onDone} />
            )}
          </div>
        )}
      </div>
      {open && people && <People server={server} now={now} isAdmin={isAdmin} onDone={onDone} />}
    </li>
  );
}

function DisableDialog({ server, onDone }: { server: ControlledServer; onDone: (outcome: Outcome) => void }) {
  const people = server.signIn === "personal" && server.connected > 0;
  const result = useRef<Outcome>(undefined);
  return (
    <ActionDialog
      trigger="Switch off"
      title={`Switch ${server.title} off`}
      action={`Switch ${server.title} off`}
      danger
      run={async (form) => {
        const everyone = form.get("disconnect") === "on";
        const state = await mutate<ToolControl>("PUT", disabledPath(server.key), {
          reason: String(form.get("reason")).trim(),
          disconnect: everyone,
        });
        const lines = ["Every replica refuses requests to it within 2 seconds and closes the ones that are open."];
        if (everyone) {
          const count = state.disconnected ?? 0;
          lines.push(
            `The gateway deleted ${count === 1 ? "1 sign-in" : `${count} sign-ins`} there. Those people connect again once it is on.`,
          );
        }
        result.current = { title: `${server.title} is switched off`, lines };
      }}
      onDone={() => result.current && onDone(result.current)}
    >
      <p>
        Within 2 seconds nobody reaches {server.title} through the gateway, and requests that are open there are closed.
        The other servers go on.
      </p>
      <Field label="Why" hint="People whose requests are refused read this. It also goes into the audit log.">
        <Textarea name="reason" required maxLength={500} />
      </Field>
      {people && (
        <label className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2.5">
          <input type="checkbox" name="disconnect" className="mt-1 size-4 accent-foreground" />
          <span>
            <span className="font-semibold">
              Also delete {server.connected === 1 ? "the 1 sign-in" : `all ${server.connected} sign-ins`} there
            </span>
            <span className="block text-sm text-muted-foreground">
              For when the tokens themselves are in doubt. The gateway asks {server.title} to stop accepting them, and
              everyone has to connect again afterwards. This can't be undone.
            </span>
          </span>
        </label>
      )}
    </ActionDialog>
  );
}

/** Switching on needs no second question: it restores what was there. */
function EnableButton({
  server,
  everythingOff,
  onDone,
}: {
  server: ControlledServer;
  everythingOff: boolean;
  onDone: (outcome: Outcome) => void;
}) {
  const [busy, setBusy] = useState(false);
  return (
    <Button
      variant="outline"
      size="sm"
      disabled={busy}
      onClick={async () => {
        setBusy(true);
        try {
          await mutate<ToolControl>("DELETE", disabledPath(server.key));
          onDone({
            title: `${server.title} is on again`,
            lines: [
              everythingOff
                ? "People still can't reach it: MCP as a whole is off."
                : "People reach it again within 2 seconds. Whoever lost their sign-in connects again.",
            ],
            partly: everythingOff,
          });
        } catch (cause) {
          const error = cause instanceof ApiError ? cause : new ApiError(0, "The change failed.", ["Try again."]);
          onDone({ title: `${server.title} is still off`, lines: [error.message, ...error.advice], partly: true });
        } finally {
          setBusy(false);
        }
      }}
    >
      {busy ? "Switching on" : "Switch on"}
    </Button>
  );
}

/** Who has a sign-in at a server, each with the way to take it away. */
function People({
  server,
  now,
  isAdmin,
  onDone,
}: {
  server: ControlledServer;
  now: number;
  isAdmin: boolean;
  onDone: (outcome: Outcome) => void;
}) {
  const people = useApi<PersonConnectionList>(connectionsPath(server.key));
  const [find, setFind] = useState("");
  const [all, setAll] = useState(false);
  return (
    <div className="mt-3 pl-5">
      <Result from={people} rows={3}>
        {({ items, truncated }) => (
          <>
            {items.length > peopleAtOnce && (
              <Input
                aria-label={`Find a person at ${server.title}`}
                placeholder="Find a person by name or ID"
                value={find}
                onChange={(event) => setFind(event.target.value)}
                className="mb-2 max-w-sm"
              />
            )}
            {matchingPeople(items, find).length === 0 && (
              <p className="py-2">Nobody like this is signed in at {server.title}.</p>
            )}
            <ul className="max-w-3xl border-t empty:border-t-0">
              {matchingPeople(items, find)
                .slice(0, all ? undefined : peopleAtOnce)
                .map((person) => (
                  <li
                    key={person.user}
                    className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-1 border-b py-2"
                  >
                    <span className="min-w-0">
                      <span className="font-semibold">
                        <UserName id={person.user} name={person.userName} />
                      </span>
                      <span className="block text-sm text-muted-foreground">
                        {person.lost ? (
                          <span className="font-semibold text-warning">
                            {server.title} no longer accepts the sign-in.{" "}
                          </span>
                        ) : null}
                        Connected <Moment time={person.connectedAt} now={now} />, renewed{" "}
                        <Moment time={person.renewedAt} now={now} />
                      </span>
                    </span>
                    {isAdmin && (
                      <DisconnectDialog
                        person={person}
                        title={server.title}
                        onDone={(outcome) => {
                          people.reload();
                          onDone(outcome);
                        }}
                      />
                    )}
                  </li>
                ))}
            </ul>
            {!all && matchingPeople(items, find).length > peopleAtOnce && (
              <div className="mt-3">
                <Button variant="outline" size="sm" onClick={() => setAll(true)}>
                  Show the other {matchingPeople(items, find).length - peopleAtOnce}
                </Button>
              </div>
            )}
            {truncated && (
              <p className="mt-2 text-sm text-muted-foreground">There are more people than this list holds.</p>
            )}
          </>
        )}
      </Result>
    </div>
  );
}

function DisconnectDialog({
  person,
  title,
  onDone,
}: {
  person: PersonConnection;
  title: string;
  onDone: (outcome: Outcome) => void;
}) {
  const name = person.userName || person.user;
  const result = useRef<Outcome>(undefined);
  return (
    <ActionDialog
      trigger="Disconnect"
      title={`Disconnect ${name} from ${title}`}
      action="Disconnect"
      danger
      run={async (form) => {
        const done = await mutate<ToolDisconnection>("POST", disconnectionsPath, {
          user: person.user,
          server: person.server,
          reason: String(form.get("reason") ?? "").trim(),
        });
        result.current = {
          title: `${name} is disconnected from ${title}`,
          lines: disconnectionSentences(done, name, () => title),
          partly: done.removed.some((gone) => !gone.revoked),
        };
      }}
      onDone={() => result.current && onDone(result.current)}
    >
      <p>
        The gateway deletes the sign-in it keeps for {name} at {title}, asks {title} to stop accepting it, and closes
        what they have open there within 2 seconds.
      </p>
      <p>They can connect again. To keep them out, block them on their page under People.</p>
      <Field label="Why" hint="Optional. Goes into the audit log.">
        <Input name="reason" maxLength={500} />
      </Field>
    </ActionDialog>
  );
}

function SessionRow({
  session,
  title,
  now,
  isAdmin,
  onDone,
}: {
  session: ToolSession;
  title: string;
  now: number;
  isAdmin: boolean;
  onDone: (outcome: Outcome) => void;
}) {
  const name = session.userName || session.user;
  const client = clientName(session);
  const result = useRef<Outcome>(undefined);
  return (
    <li className="grid gap-x-8 gap-y-2 border-b py-3 md:grid-cols-[minmax(0,1fr)_auto] md:items-start">
      <div className="min-w-0">
        <p className="flex flex-wrap items-baseline gap-x-3">
          <span className="font-bold">
            <UserName id={session.user} name={session.userName} /> at {title}
          </span>
          {session.ended && <Badge variant="quiet">Ended</Badge>}
        </p>
        <p className="text-pretty">
          {sessionSentence(session)}
          {client ? `, with ${client}` : ""}. Last call <Moment time={session.last} now={now} />, first{" "}
          <Moment time={session.first} now={now} />.
        </p>
        {session.ended && (
          <p className="text-pretty text-muted-foreground">
            Ended <Moment time={session.ended.at} now={now} />
            {session.ended.by && (
              <>
                {" "}
                by <UserName id={session.ended.by} name={session.ended.byName} />
              </>
            )}
            {session.ended.reason ? <>: “{session.ended.reason}”</> : "."}
          </p>
        )}
        <p className="text-sm text-muted-foreground">
          Session <Id value={session.session} what="the session ID" />.{" "}
          <Link href={sessionCallsHref(session.session)}>See what it called</Link>
        </p>
      </div>
      {isAdmin && !session.ended && (
        <div>
          <ActionDialog
            trigger="End session"
            title={`End the session of ${name}`}
            action="End session"
            danger
            run={async (form) => {
              await mutate<ToolStop>("POST", endingsPath, {
                session: session.session,
                reason: String(form.get("reason") ?? "").trim(),
              });
              result.current = {
                title: `The session of ${name} at ${title} is ended`,
                lines: [
                  "Every replica closes what it has open within 2 seconds, and its ID is no longer accepted.",
                  "The client is told to start a new session, and most do so by themselves.",
                ],
              };
            }}
            onDone={() => result.current && onDone(result.current)}
          >
            <p>
              The gateway closes what this session has open at {title} within 2 seconds and stops accepting its ID. The
              client is told to start over, and most do so by themselves, so this stops a session that is stuck or runs
              away.
            </p>
            <p>
              {name} keeps their sign-in. To keep them from {title}, disconnect them under Servers.
            </p>
            <Field label="Why" hint="Optional. Goes into the audit log.">
              <Input name="reason" maxLength={500} />
            </Field>
          </ActionDialog>
        </div>
      )}
    </li>
  );
}
