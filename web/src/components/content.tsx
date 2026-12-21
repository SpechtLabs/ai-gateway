"use client";

import { useState } from "react";
import { CopyButton } from "@/components/copy";
import { Segmented } from "@/components/segmented";
import { useMe } from "@/components/session-context";
import { Button } from "@/components/ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useApi } from "@/lib/api/hooks";
import type { StoredBody, StoredContent, UsageEvent } from "@/lib/api/types.gen";
import { bytes, foldAbove, type Part, readable, startOf, type Turn } from "@/lib/content";
import { count, span } from "@/lib/format";
import { formatNames } from "@/lib/models";
import { cn } from "@/lib/utils";

/**
 * What a request carried, when the gateway keeps that. It is fetched only
 * when the person asks for it, because the gateway writes every reading into
 * its audit log. Without stored content nothing is shown at all.
 */
export function Carried({ event }: { event: UsageEvent }) {
  const [asked, setAsked] = useState(false);
  const loaded = useApi<StoredContent>(
    asked ? `/api/v1/usage/events/${encodeURIComponent(event.requestId)}/content` : null,
  );
  const kept = useMe().data?.contentStorage;
  if (!event.content) {
    // A gateway that keeps nothing says nothing. One that does owes a word about the request it has nothing of.
    if (!kept) return null;
    return (
      <section className="border-t pt-3">
        <h4 className="font-bold">What it carried</h4>
        <p className="mt-1 max-w-prose text-muted-foreground">{notKept(event.contentNotKept, kept.retentionHours)}</p>
      </section>
    );
  }
  return (
    <section className="border-t pt-3">
      <h4 className="font-bold">What it carried</h4>
      {event.content === "restricted" ? (
        <p className="mt-1 max-w-prose text-muted-foreground">
          The gateway keeps what was sent and what came back, but you may not read it. Only admins it names as readers
          can, also for your own requests.
        </p>
      ) : !asked ? (
        <p className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1">
          <Button variant="outline" size="sm" onClick={() => setAsked(true)}>
            Show what was sent and what came back
          </Button>
          <span className="text-sm text-muted-foreground">Opening it is written into the audit log.</span>
        </p>
      ) : loaded.error ? (
        <p className="mt-1 text-muted-foreground">
          {loaded.error.status === 404
            ? "The gateway no longer has it. It deletes what it kept after a while."
            : loaded.error.message}{" "}
          {loaded.error.status !== 404 && loaded.error.status !== 403 && (
            <button type="button" className="link" onClick={loaded.reload}>
              Try again
            </button>
          )}
        </p>
      ) : !loaded.data ? (
        <p className="mt-1 text-muted-foreground">Fetching it.</p>
      ) : (
        <Bodies content={loaded.data} />
      )}
    </section>
  );
}

export function Bodies({ content }: { content: StoredContent }) {
  return (
    <Tabs defaultValue="sent" className="mt-2">
      <TabsList>
        <TabsTrigger value="sent">What was sent</TabsTrigger>
        {content.forwarded && <TabsTrigger value="forwarded">As the provider got it</TabsTrigger>}
        {content.answer && <TabsTrigger value="answer">What came back</TabsTrigger>}
      </TabsList>
      <TabsContent value="sent">
        <Body stored={content.sent} what="what was sent" />
        <Headers headers={content.sent.headers} />
      </TabsContent>
      {content.forwarded && (
        <TabsContent value="forwarded">
          <Body stored={content.forwarded} what="what the provider got" />
        </TabsContent>
      )}
      {content.answer && (
        <TabsContent value="answer">
          <Body stored={content.answer} what="what came back" />
        </TabsContent>
      )}
    </Tabs>
  );
}

/** The headers the program sent. The gateway keeps none that carries a credential. */
function Headers({ headers }: { headers?: Record<string, string[]> }) {
  const names = Object.keys(headers ?? {}).sort((left, right) => left.localeCompare(right));
  if (!headers || names.length === 0) return null;
  return (
    <details className="mt-3 max-w-5xl">
      <summary className="link w-fit cursor-pointer text-sm">
        {names.length === 1 ? "1 header" : `${names.length} headers`}. The gateway kept none that looks like a
        credential
      </summary>
      <dl className="mt-2 grid gap-x-4 gap-y-1 font-mono text-sm sm:grid-cols-[minmax(0,auto)_minmax(0,1fr)]">
        {names.map((name) => (
          <div key={name} className="contents">
            <dt className="text-muted-foreground">{name}</dt>
            <dd className="[overflow-wrap:anywhere] max-sm:mb-1">{headers[name].join(", ")}</dd>
          </div>
        ))}
      </dl>
    </details>
  );
}

/** Why a gateway that keeps content has none of one request. Without a reason the gateway can't tell. */
export function notKept(why: UsageEvent["contentNotKept"], retentionHours: number): string {
  switch (why) {
    case "policy":
      return "Nothing was kept. A rule says that nobody may store what this request carried, and that holds for the gateway too.";
    case "expired":
      return `It is gone. The gateway deletes what it kept after ${span(retentionHours)}.`;
    case "pending":
      return "Not stored yet. The gateway stores a request up to two minutes after it started, so look again in a moment.";
    default:
      return "The gateway has nothing of this request and can't say why. It may not have kept content yet when the request ran, or the content was lost on its way.";
  }
}

const views = [
  { value: "read", label: "To read" },
  { value: "raw", label: "Raw JSON" },
] as const;

function Body({ stored, what }: { stored: StoredBody; what: string }) {
  const parsed = readable(stored);
  const [view, setView] = useState<"read" | "raw">("read");
  // A body that was cut off is no JSON any more, so only its text can be shown.
  const raw = !parsed || view === "raw";
  return (
    <div className="max-w-5xl space-y-3">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        {parsed && <Segmented label="How to show it" value={view} options={views} onChange={setView} />}
        <CopyButton text={stored.body} what={`${what} as JSON`}>
          Copy the JSON
        </CopyButton>
        <span className="text-sm text-muted-foreground">
          {formatNames[stored.format]?.label ?? stored.format} format
          {stored.bytes !== undefined && `, ${bytes(stored.bytes)}`}
        </span>
      </div>
      {stored.truncated && (
        <p className="border-l-4 border-warning-fill pl-3 text-pretty">
          <strong className="font-bold">{parsed ? "Only a part was kept." : "Only the start was kept."}</strong> The
          gateway stores {bytes(new Blob([stored.body]).size)}
          {stored.bytes !== undefined && ` of the ${bytes(stored.bytes)}`} this body had,{" "}
          {parsed
            ? "so its long texts end early, each where it says [CUT]"
            : "so it ends in the middle and can only be shown as text"}
          .
        </p>
      )}
      {raw ? (
        <pre
          // biome-ignore lint/a11y/noNoninteractiveTabindex: a long line scrolls, and keys must reach it.
          tabIndex={0}
          className="max-h-[32rem] overflow-auto rounded-sm bg-background p-3 font-mono text-sm leading-relaxed whitespace-pre-wrap [overflow-wrap:anywhere]"
        >
          {parsed ? JSON.stringify(JSON.parse(stored.body), null, 2) : stored.body}
        </pre>
      ) : (
        <Conversation body={parsed} />
      )}
    </div>
  );
}

const roles: Record<Turn["role"], string> = {
  system: "Instructions",
  user: "Person",
  assistant: "Model",
  tool: "Tool",
};

function Conversation({ body }: { body: NonNullable<ReturnType<typeof readable>> }) {
  return (
    <div className="space-y-3">
      {(body.settings.length > 0 || body.tools.length > 0) && (
        <p className="text-sm text-pretty text-muted-foreground">
          {body.settings
            .map(([name, value]) => `${name} ${value === "true" ? "yes" : value === "false" ? "no" : value}`)
            .join(", ")}
          {body.settings.length > 0 && body.tools.length > 0 && ". "}
          {body.tools.length > 0 &&
            `${count(body.tools.length)} ${body.tools.length === 1 ? "tool" : "tools"} offered: ${body.tools.join(", ")}`}
          .
        </p>
      )}
      {body.turns.length === 0 ? (
        <p className="text-muted-foreground">It holds no messages. The raw JSON shows what it holds.</p>
      ) : (
        <ol className="space-y-3">
          {body.turns.map((turn, index) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: a conversation has no other order.
            <li key={index} className="grid gap-x-4 gap-y-1 sm:grid-cols-[7.5rem_minmax(0,1fr)]">
              <p className={cn("font-bold", turn.role === "system" && "font-normal text-muted-foreground")}>
                {roles[turn.role]}
              </p>
              <div className="min-w-0 space-y-2">
                {turn.parts.map((part, position) => (
                  // biome-ignore lint/suspicious/noArrayIndexKey: the parts of a message keep their order.
                  <PartBlock key={position} part={part} />
                ))}
              </div>
            </li>
          ))}
        </ol>
      )}
    </div>
  );
}

const captions: Record<Part["kind"], (name?: string) => string> = {
  text: () => "",
  thinking: () => "Thinking",
  tool_call: (name) => `Called ${name || "a tool"} with`,
  tool_result: () => "The tool returned",
  other: (name) => `A part of the kind ${name}, as it came`,
};

function PartBlock({ part }: { part: Part }) {
  const [whole, setWhole] = useState(false);
  const long = part.text.length > foldAbove;
  const text = long && !whole ? startOf(part.text) : part.text;
  const fold = long && (
    <button type="button" className="link mt-1 block text-sm" aria-expanded={whole} onClick={() => setWhole(!whole)}>
      {whole ? "Show less" : `Show all ${count(part.text.length)} characters`}
    </button>
  );
  if (part.kind === "text") {
    return (
      <div>
        <p className="max-w-prose whitespace-pre-wrap">
          {text}
          {long && !whole && " …"}
        </p>
        {fold}
      </div>
    );
  }
  return (
    <figure className={cn("border-l-2 pl-3", part.kind === "tool_call" ? "border-foreground" : "border-input")}>
      <figcaption className="text-sm text-muted-foreground">{captions[part.kind](part.name)}</figcaption>
      <pre className="overflow-x-auto font-mono text-sm leading-relaxed whitespace-pre-wrap [overflow-wrap:anywhere]">
        {text}
        {long && !whole && "\n…"}
      </pre>
      {fold}
    </figure>
  );
}
