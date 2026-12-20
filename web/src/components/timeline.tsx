"use client";

import { Flag, TriangleAlert } from "lucide-react";
import { useState } from "react";
import { ModelName, ModelSwatch, Money } from "@/components/values";
import type { UsageEvent } from "@/lib/api/types.gen";
import { compact, duration, money, timeOfDay } from "@/lib/format";
import { backgroundClass, modelLine } from "@/lib/model-lines";
import { agentLabel, type Lane, lanes, ownName, type TimeScale, timeScale } from "@/lib/timeline";
import { inputTokens } from "@/lib/usage";
import { useWidth } from "@/lib/use-width";
import { cn } from "@/lib/utils";

/**
 * When each request ran, with a lane for the main agent and one for each
 * subagent below the agent that started it. A pale start is the wait for the
 * first byte.
 */
export function Timeline({
  events,
  selected,
  onSelect,
}: {
  events: UsageEvent[];
  selected?: string;
  onSelect: (event: UsageEvent) => void;
}) {
  const [hovered, setHovered] = useState<UsageEvent>();
  const scale = timeScale(events);
  const all = lanes(events);

  const models = [...new Set(events.map(({ model }) => model))];

  return (
    <div>
      <ul className="mb-3 flex flex-wrap gap-x-5 gap-y-1 text-sm">
        {models.map((model) => (
          <li key={model}>
            <ModelName model={model} />
          </li>
        ))}
      </ul>
      <div className="relative">
        <Breaks scale={scale} />
        {all.map((lane) => (
          <LaneRow
            key={lane.agent}
            lane={lane}
            scale={scale}
            selected={selected}
            onHover={setHovered}
            onSelect={onSelect}
          />
        ))}
      </div>
      <Axis scale={scale} />
      <p className="mt-2 min-h-11 text-sm text-muted-foreground sm:min-h-5" aria-hidden>
        {hovered ? <Summary event={hovered} /> : "Point at a bar to read the request, press it to open it below."}
      </p>
    </div>
  );
}

// The labels take a fixed column, so every layer uses the same inset.
const inset = "left-28 right-1 sm:left-52";

function LaneRow({
  lane,
  scale,
  selected,
  onHover,
  onSelect,
}: {
  lane: Lane;
  scale: TimeScale;
  selected?: string;
  onHover: (event?: UsageEvent) => void;
  onSelect: (event: UsageEvent) => void;
}) {
  return (
    <div className="relative border-t border-border py-1.5 first:border-foreground">
      <div className="absolute inset-y-0 left-0 flex w-28 items-center pr-2 sm:w-52">
        {lane.rails.map((passes, index) => (
          // biome-ignore lint/suspicious/noArrayIndexKey: the levels of a tree have no other name
          <span key={index} aria-hidden className="relative h-full w-3 shrink-0">
            {passes && <span className="absolute inset-y-0 left-1 w-px bg-foreground" />}
          </span>
        ))}
        {lane.depth > 0 && (
          <span aria-hidden className="relative mr-1.5 h-full w-3 shrink-0">
            <span className={cn("absolute top-0 left-1 w-px bg-foreground", lane.last ? "h-1/2" : "h-full")} />
            <span className="absolute top-1/2 left-1 h-px w-2 bg-foreground" />
          </span>
        )}
        <span className="min-w-0 leading-tight">
          <LaneName lane={lane} />
          {lane.rows.length > 1 && (
            <span
              className="block truncate text-[0.8125rem] text-muted-foreground"
              title={
                lane.agent
                  ? "This agent had more than one request open at the same time."
                  : "More than one request was open at the same time. The program didn't say whether a subagent sent some of them."
              }
            >
              several at once
            </span>
          )}
        </span>
        <Money micros={lane.costMicros} className="ml-auto pl-2 text-sm tabular-nums max-sm:hidden" />
      </div>
      {lane.rows.map((row) => (
        <div key={row[0].requestId} className="relative h-5">
          <div className={cn("absolute inset-y-0", inset)}>
            {row.map((event) => (
              <Block
                key={event.requestId}
                event={event}
                scale={scale}
                selected={selected === event.requestId}
                onHover={onHover}
                onSelect={onSelect}
              />
            ))}
          </div>
        </div>
      ))}
    </div>
  );
}

function LaneName({ lane }: { lane: Lane }) {
  if (!lane.agent) return <span className="block truncate font-bold">Main agent</span>;
  // The ID tells two subagents with the same name apart.
  const title = lane.name ? `${lane.name}, ${lane.agent}` : lane.agent;
  return (
    <span className="block truncate" title={title}>
      {lane.name ? ownName(lane.name) : agentLabel(lane.agent)}
    </span>
  );
}

function Block({
  event,
  scale,
  selected,
  onHover,
  onSelect,
}: {
  event: UsageEvent;
  scale: TimeScale;
  selected: boolean;
  onHover: (event?: UsageEvent) => void;
  onSelect: (event: UsageEvent) => void;
}) {
  const start = Date.parse(event.startedAt);
  const left = scale.position(start);
  const width = scale.position(start + event.durationMillis) - left;
  const wait = event.durationMillis ? Math.min(1, event.firstByteMillis / event.durationMillis) : 1;
  const failed = event.status >= 400;
  const flagged = Boolean(event.findings?.length);
  const color = failed ? "bg-critical-fill" : backgroundClass[modelLine(event.model).slot];

  return (
    <button
      type="button"
      // Requests are thin. The table below is the way in for the keyboard.
      tabIndex={-1}
      aria-label={describe(event)}
      onPointerEnter={() => onHover(event)}
      onPointerLeave={() => onHover(undefined)}
      onClick={() => onSelect(event)}
      // A short failure would otherwise disappear below the next request.
      className={cn("group absolute inset-y-0 min-w-1 px-px", (failed || flagged) && "z-10", failed && "min-w-2")}
      style={{ left: `${left * 100}%`, width: `${width * 100}%` }}
    >
      <span
        className={cn(
          "relative mt-[2px] block h-4 overflow-hidden group-hover:brightness-110",
          selected && "outline-2 outline-offset-1 outline-foreground",
        )}
      >
        <span className={cn("absolute inset-0", color, !failed && "opacity-40")} />
        {/* The pale part is the wait. A line in the full color keeps it visible against the page. */}
        {!failed && <span className={cn("absolute inset-x-0 bottom-0 h-0.5", color)} />}
        {!failed && <span className={cn("absolute inset-y-0 right-0", color)} style={{ left: `${wait * 100}%` }} />}
      </span>
      {failed && <TriangleAlert aria-hidden className="absolute -top-1 left-0 size-3 fill-background text-critical" />}
      {flagged && !failed && (
        <Flag aria-hidden className="absolute -top-1 left-0 size-3 fill-background text-warning" />
      )}
    </button>
  );
}

function describe(event: UsageEvent): string {
  const failure = event.status >= 400 ? `, failed with ${event.status}` : "";
  return `${timeOfDay(event.startedAt, true)}, ${event.model}, ${duration(event.durationMillis)}, ${money(event.costMicros)}${failure}`;
}

function Summary({ event }: { event: UsageEvent }) {
  return (
    <>
      <ModelSwatch model={event.model} />
      <span className="text-foreground">{event.model}</span> at {timeOfDay(event.startedAt, true)},{" "}
      {duration(event.durationMillis)} with {duration(event.firstByteMillis)} to the first byte,{" "}
      {compact(inputTokens(event.usage))} in and {compact(event.usage.output)} out,{" "}
      <span className="text-foreground">{money(event.costMicros)}</span>
      {event.status >= 400 && `, failed with ${event.status} ${event.error ?? ""}`}
      {event.findings?.length ? `, ${event.findings.map(({ reason }) => reason).join(", ")}` : ""}
    </>
  );
}

function Breaks({ scale }: { scale: TimeScale }) {
  return (
    <div className={cn("pointer-events-none absolute inset-y-0", inset)} aria-hidden>
      {scale.breaks.map((pause) => (
        <div
          key={pause.from}
          className="absolute inset-y-0 bg-muted"
          style={{ left: `${pause.from * 100}%`, width: `${(pause.to - pause.from) * 100}%` }}
        />
      ))}
    </div>
  );
}

const labelWidth = 48;

/** The start of every stretch of work. Labels that would touch are left out. */
function Axis({ scale }: { scale: TimeScale }) {
  const [frame, width] = useWidth();
  let free = 0;
  const ticks = scale.spans
    .map(({ start }) => ({ start, x: scale.position(start) * width }))
    .filter(({ x }) => {
      if (x < free || x + labelWidth > width) return false;
      free = x + labelWidth;
      return true;
    });
  return (
    <div className="relative h-6 border-t border-foreground" aria-hidden>
      <div ref={frame} className={cn("absolute inset-y-0", inset)}>
        {ticks.map(({ start, x }) => (
          <span
            key={start}
            className="absolute top-0 border-l border-foreground pt-1 pl-1.5 text-[0.8125rem] leading-none text-muted-foreground tabular-nums"
            style={{ left: x }}
          >
            {timeOfDay(start)}
          </span>
        ))}
      </div>
    </div>
  );
}
