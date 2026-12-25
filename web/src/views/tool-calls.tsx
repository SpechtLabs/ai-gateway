"use client";

import { Ban, ChevronRight, Eraser, Flag } from "lucide-react";
import { useState } from "react";
import { More } from "@/components/more";
import { ScopePicker } from "@/components/scope-picker";
import { Segmented } from "@/components/segmented";
import { useMe, useScope } from "@/components/session-context";
import { RangePicker } from "@/components/spend";
import { Empty, Result } from "@/components/states";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { NativeSelect } from "@/components/ui/native-select";
import { Id, Moment, TimeSpan, UserName } from "@/components/values";
import { usePages } from "@/lib/api/hooks";
import type { ToolCall, ToolCallList, ToolServer } from "@/lib/api/types.gen";
import { fullTime } from "@/lib/format";
import { bytes, callsLead, callsPath, clientName, decisionChoices, decisionOf } from "@/lib/tool-calls";
import { rangeOf, useUrlState } from "@/lib/url-state";
import { cn } from "@/lib/utils";

/**
 * Every call of a tool that went through the gateway, and every one it
 * refused. A line says who called what and what the gateway decided. What a
 * call carried is not here: the gateway doesn't keep it.
 */
export function ToolCalls({ servers, now }: { servers: readonly ToolServer[]; now: number }) {
  const me = useMe();
  const { everyone } = useScope();
  const [rangeValue, setRange] = useUrlState("range", "7");
  const [decision, setDecision] = useUrlState("decision", "all");
  const [server, setServer] = useUrlState("server");
  const [tool, setTool] = useUrlState("tool");
  const [session, setSession] = useUrlState("session");
  const range = rangeOf(rangeValue, now);
  const all = everyone && me.canView;
  const titles = new Map(servers.map(({ key, title }) => [key, title]));

  const pages = usePages<ToolCallList>(
    // Without a name a viewer would get everybody's, so "mine" waits until the gateway said who is asking.
    all || me.data
      ? callsPath({ range, user: all ? undefined : me.data?.user, server, tool, decision, session })
      : null,
    ({ nextPage }) => (nextPage ? { page: nextPage } : undefined),
  );
  const filtered = decision !== "all" || Boolean(server) || Boolean(tool) || Boolean(session);
  const clear = () => {
    setDecision("all");
    setServer("");
    setTool("");
    setSession("");
  };

  return (
    <>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-3">
        <Segmented label="Which calls" value={decision} options={decisionChoices} onChange={setDecision} />
        {servers.length > 1 && (
          <NativeSelect
            aria-label="Server"
            value={server}
            onChange={(event) => {
              setServer(event.target.value);
              setTool("");
            }}
          >
            <option value="">Every server</option>
            {servers.map(({ key, title }) => (
              <option key={key} value={key}>
                {title}
              </option>
            ))}
          </NativeSelect>
        )}
        <span className="grow" />
        <ScopePicker />
        <RangePicker value={rangeValue} onChange={setRange} />
      </div>
      {tool && (
        <p className="flex flex-wrap items-center gap-x-3">
          <span>
            Only calls of <span className="font-mono text-[0.9375em]">{tool}</span>
          </span>
          <Button variant="outline" size="sm" onClick={() => setTool("")}>
            Show every tool
          </Button>
        </p>
      )}
      {session && (
        <p className="flex flex-wrap items-center gap-x-3">
          <span>
            Only calls of the session <span className="font-mono text-[0.9375em]">{session}</span>
          </span>
          <Button variant="outline" size="sm" onClick={() => setSession("")}>
            Show every session
          </Button>
        </p>
      )}
      <Result from={{ ...pages, data: pages.items, error: pages.items ? undefined : pages.error }} rows={8}>
        {(items) =>
          items.length ? (
            <div>
              <p className="mb-4 max-w-3xl text-lg text-pretty">
                {callsLead(items, { more: Boolean(pages.more), everyone: all, days: range.days, filtered })}
              </p>
              <ul className="border-t-2 border-foreground">
                {items.map((item) => (
                  <Row
                    key={item.id}
                    item={item}
                    now={now}
                    showUser={all}
                    title={titles.get(item.server) ?? item.server}
                    onTool={() => {
                      setServer(item.server);
                      setTool(item.tool);
                    }}
                  />
                ))}
              </ul>
              <More pages={pages} />
            </div>
          ) : filtered ? (
            <Empty title="No call like this" action={<Button onClick={clear}>Show every call</Button>}>
              {range.days === 1 ? "Today" : `In the last ${range.days} days`} nothing matches what you chose. Choose a
              longer time, or look at every call.
            </Empty>
          ) : (
            <Empty title={all ? "Nobody's agent called a tool" : "Your agent called no tool"}>
              {range.days === 1 ? "Today" : `In the last ${range.days} days`} no call of a tool went through the
              gateway. A call shows up here a few seconds after it ends, whether it reached its server or the gateway
              refused it.
            </Empty>
          )
        }
      </Result>
    </>
  );
}

/** What the gateway did with a call, as a word with an icon. A call that went through as it came gets none. */
function Outcome({ call }: { call: ToolCall }) {
  switch (decisionOf(call)) {
    case "denied":
      return (
        <Badge variant="critical">
          <Ban aria-hidden />
          Refused
        </Badge>
      );
    case "redacted":
      return (
        <Badge variant="warning">
          <Eraser aria-hidden />
          Secret taken out
        </Badge>
      );
    case "flagged":
      return (
        <Badge variant="warning">
          <Flag aria-hidden />
          Noted
        </Badge>
      );
    default:
      return null;
  }
}

function Row({
  item,
  now,
  showUser,
  title,
  onTool,
}: {
  item: ToolCall;
  now: number;
  showUser: boolean;
  title: string;
  onTool: () => void;
}) {
  const [open, setOpen] = useState(false);
  const went = decisionOf(item) !== "denied";
  const client = clientName(item);
  return (
    <li className="border-b">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="grid w-full grid-cols-[1rem_minmax(0,1fr)] items-baseline gap-x-2 py-2.5 text-left hover:bg-muted sm:grid-cols-[1rem_8rem_minmax(0,1fr)]"
      >
        <ChevronRight aria-hidden className={cn("size-4 self-center transition-transform", open && "rotate-90")} />
        <span className="font-bold tabular-nums max-sm:col-start-2">
          <Moment time={item.at} now={now} />
        </span>
        <span className="min-w-0 max-sm:col-start-2">
          <span className="flex flex-wrap items-baseline gap-x-3">
            <span className="min-w-0">
              <span className="font-mono text-[0.9375em] font-bold break-all">{item.tool || "(no name)"}</span> of{" "}
              {title}
            </span>
            <Outcome call={item} />
          </span>
          {item.why && <span className="block text-pretty">{item.why}</span>}
          <span className="block text-sm text-muted-foreground">
            {showUser && (
              <>
                <UserName id={item.user} name={item.userName} />
                {client || went ? ", " : ""}
              </>
            )}
            {client && `${showUser ? "with" : "With"} ${client}`}
            {client && went ? ", " : ""}
            {went && (
              <>
                {client || showUser ? "answered in" : "Answered in"} <TimeSpan millis={item.durationMillis} />
              </>
            )}
          </span>
        </span>
      </button>
      {open && <Details item={item} title={title} went={went} onTool={onTool} />}
    </li>
  );
}

function Details({ item, title, went, onTool }: { item: ToolCall; title: string; went: boolean; onTool: () => void }) {
  const mono = "font-mono text-sm";
  return (
    <div className="pt-2 pb-4 pl-6">
      <dl className="grid max-w-4xl grid-cols-[6rem_minmax(0,1fr)] gap-x-2 gap-y-1 sm:grid-cols-[8rem_minmax(0,1fr)] [&>dd]:min-w-0 [&>dd]:break-words [&>dt]:text-muted-foreground">
        <dt>When</dt>
        <dd>{fullTime(item.at)}</dd>
        <dt>Server</dt>
        <dd>{title === item.server ? title : `${title} (${item.server})`}</dd>
        <dt>Arguments</dt>
        <dd>{bytes(item.argumentBytes)}. The gateway keeps their size, never what they said.</dd>
        {item.secrets?.length ? (
          <>
            <dt>Looked like</dt>
            <dd>{item.secrets.join(", ")}</dd>
          </>
        ) : null}
        {item.reason && (
          <>
            <dt>Reason</dt>
            <dd className={mono}>{item.reason}</dd>
          </>
        )}
        {item.rule && (
          <>
            <dt>Rule</dt>
            <dd className={mono}>{item.rule}</dd>
          </>
        )}
        {went && (
          <>
            <dt>Answer</dt>
            <dd>
              Status {item.status} after {item.durationMillis} ms
            </dd>
          </>
        )}
        {item.session && (
          <>
            <dt>Session</dt>
            <dd>
              <Id value={item.session} what="the session ID" />
            </dd>
          </>
        )}
        {item.revision && (
          <>
            <dt>Protocol</dt>
            <dd>{item.revision}</dd>
          </>
        )}
        <dt>Call</dt>
        <dd>
          <Id value={item.id} what="the ID of the call" />
        </dd>
      </dl>
      <Button variant="outline" size="sm" className="mt-3" onClick={onTool}>
        Show only calls of this tool
      </Button>
    </div>
  );
}
