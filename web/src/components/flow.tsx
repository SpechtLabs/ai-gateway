"use client";

import Link from "next/link";
import { type KeyboardEvent, type PointerEvent, type ReactNode, useMemo, useRef, useState } from "react";
import { Segmented } from "@/components/segmented";
import { Section } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ModelName, Money } from "@/components/values";
import type { UsageSummaryRow } from "@/lib/api/types.gen";
import {
  bandPath,
  type Flow,
  type FlowLink,
  type FlowNode,
  type FlowScale,
  type FlowTarget,
  layoutFlow,
  threadPath,
  traceFlow,
} from "@/lib/flow";
import { count, money, percent } from "@/lib/format";
import { fillClass, modelLine } from "@/lib/model-lines";
import { useUrlState } from "@/lib/url-state";
import { useWidth } from "@/lib/use-width";
import { cn } from "@/lib/utils";

const dimensions = ["client", "model", "upstream"] as const;
const titles = ["Used with", "Model", "Provider"];
const kinds = ["tools", "models", "providers"];
const scales = [
  { value: "linear", label: "To scale" },
  { value: "sqrt", label: "Square root" },
  { value: "log", label: "Logarithmic" },
] as const;

const bar = 8;
/** The thinnest band, and the narrowest place that can be pointed at. */
const least = 3;
const reach = 16;
const longestTable = 100;

const strokeClass = [
  "",
  "stroke-series-1",
  "stroke-series-2",
  "stroke-series-3",
  "stroke-series-4",
  "stroke-series-5",
  "stroke-series-6",
  "stroke-series-7",
  "stroke-series-8",
];

/** One name of a filter on the search page, such as the model of a band. */
export type FlowCondition = { dimension: string; value: string };

/**
 * Where the money went: from the programs people use, through the models, to
 * the providers. A band can be pointed at, reached with the arrow keys and
 * opened as a list of requests. `hrefFor` builds the address of that list.
 */
export function MoneyFlow({
  rows,
  hrefFor,
}: {
  rows: UsageSummaryRow[];
  hrefFor: (conditions: FlowCondition[]) => string;
}) {
  const [scaleValue, setScale] = useUrlState("bands", "linear");
  const scale = scales.find(({ value }) => value === scaleValue)?.value ?? "linear";
  const [asTable, setAsTable] = useState(false);
  return (
    <Section
      title="Where the money went"
      description="From the tools people work with, through the models, to the providers that ran them."
      aside={
        <>
          {!asTable && <Segmented label="Height of the bands" value={scale} options={scales} onChange={setScale} />}
          <Button variant="outline" size="sm" onClick={() => setAsTable(!asTable)}>
            {asTable ? "Show the chart" : "Show as a table"}
          </Button>
        </>
      }
    >
      {asTable ? <PathTable rows={rows} hrefFor={hrefFor} /> : <Bands rows={rows} scale={scale} hrefFor={hrefFor} />}
    </Section>
  );
}

function conditionsOf(target: FlowTarget): FlowCondition[] | undefined {
  const nodes = target.link ? [target.link.from, target.link.to] : [target.node];
  // A group of small names has no single name to filter by.
  if (nodes.some((node) => node.folded)) return undefined;
  return nodes.map((node) => ({ dimension: dimensions[node.column], value: node.name }));
}

function nameOf(node: FlowNode): string {
  if (node.folded) return `${node.folded.length} smaller ${kinds[node.column]}`;
  return node.name || "unknown";
}

interface Spot {
  id: string;
  /** Names and bands take turns from left to right: 0 is the first column, 1 the bands after it. */
  lane: number;
  middle: number;
  target: FlowTarget;
}

function Bands({
  rows,
  scale,
  hrefFor,
}: {
  rows: UsageSummaryRow[];
  scale: FlowScale;
  hrefFor: (conditions: FlowCondition[]) => string;
}) {
  const [frame, width] = useWidth();
  const [open, setOpen] = useState<ReadonlySet<number>>(new Set());
  const [hovered, setHovered] = useState<string>();
  const [focused, setFocused] = useState<{ id: string; keyboard: boolean }>();
  const [pinned, setPinned] = useState<string>();
  const [current, setCurrent] = useState<string>();
  const touch = useRef(false);
  const spots = useRef(new Map<string, SVGElement>());

  const narrow = width < 640;
  // On a phone the gap between two names holds a name, so it is a line of text high.
  const gap = narrow ? 20 : 14;
  const flow = useMemo(
    () => layoutFlow(rows, dimensions, { height: narrow ? 240 : 300, scale, open, least, gap }),
    [rows, scale, open, narrow, gap],
  );
  const order = useMemo(() => spotsOf(flow), [flow]);
  const activeId = hovered ?? focused?.id ?? pinned;
  const active = order.find(({ id }) => id === activeId);
  const trace = useMemo(() => active && traceFlow(rows, flow, active.target), [rows, flow, active]);

  if (flow.total === 0) return <p className="text-muted-foreground">Nothing was spent in this time.</p>;

  // On a wide screen the outer names stand beside the chart, on a phone on top of it.
  const room = narrow ? 0 : 168;
  const x = (column: number) => room + (column * (width - 2 * room - bar)) / (dimensions.length - 1);
  const titleRoom = narrow ? 44 : 26;
  const y = (pixels: number) => titleRoom + pixels;
  const letters = narrow ? 18 : 22;
  const tabStop = order.some(({ id }) => id === current) ? current : order[0]?.id;

  const onKeyDown = (event: KeyboardEvent, spot: Spot) => {
    const next = neighbor(order, flow, spot, event.key);
    if (!next) return;
    event.preventDefault();
    setCurrent(next.id);
    spots.current.get(next.id)?.focus();
  };

  /** What every place that can be pointed at has in common. */
  const handlers = (spot: Spot, href: string | undefined, press?: () => void) => ({
    href,
    press,
    tabIndex: spot.id === tabStop ? 0 : -1,
    register: (element: Element | null) => {
      if (element) spots.current.set(spot.id, element as SVGElement);
      else spots.current.delete(spot.id);
    },
    onPointerDown: (event: PointerEvent) => {
      touch.current = event.pointerType === "touch";
    },
    onPointerEnter: (event: PointerEvent) => {
      if (event.pointerType !== "touch") setHovered(spot.id);
    },
    onPointerLeave: () => setHovered(undefined),
    onFocus: (event: React.FocusEvent<Element>) => {
      setCurrent(spot.id);
      setFocused({ id: spot.id, keyboard: event.currentTarget.matches(":focus-visible") });
    },
    onBlur: () => setFocused(undefined),
    onKeyDown: (event: KeyboardEvent) => onKeyDown(event, spot),
    // A finger can't point without pressing: the first touch reads, the second opens.
    guard: (event: React.MouseEvent) => {
      if (!touch.current || pinned === spot.id) return false;
      event.preventDefault();
      setPinned(spot.id);
      return true;
    },
  });

  const toggle = (column: number) => {
    const next = new Set(open);
    if (!next.delete(column)) next.add(column);
    setOpen(next);
    setPinned(undefined);
  };

  const drawn = [...flow.links].sort((left, right) => right.height - left.height);
  const ends = (link: FlowLink) =>
    [x(link.from.column) + bar, x(link.to.column), y(link.fromTop), y(link.toTop)] as const;

  return (
    <div ref={frame} className="min-w-0">
      {width > 0 && (
        // biome-ignore lint/a11y/useSemanticElements: a fieldset can't hold a drawing.
        <svg
          role="group"
          aria-label="Spend from tools through models to providers. Arrow keys move between names and bands, Enter opens the requests."
          width={width}
          height={titleRoom + flow.height + 6}
          className="block overflow-visible text-[0.8125rem]"
        >
          {titles.map((title, column) => (
            <text
              key={title}
              x={column === 0 ? 0 : column === 1 ? x(1) + bar / 2 : width}
              y={11}
              textAnchor={column === 0 ? "start" : column === 1 ? "middle" : "end"}
              className="fill-muted-foreground"
            >
              {title}
            </text>
          ))}

          <g aria-hidden>
            {drawn.map((link) => {
              const [x1, x2, top1, top2] = ends(link);
              const slot = modelLine(link.model).slot;
              const part = trace?.links.get(link.id) ?? 0;
              return (
                <g key={link.id}>
                  {link.floored ? (
                    // A band that is drawn thicker than it is. The dashes say so.
                    <path
                      d={threadPath(x1, x2, top1, top2, link.height)}
                      fill="none"
                      strokeWidth={link.height}
                      strokeDasharray="7 4"
                      className={cn("transition-opacity", strokeClass[slot], trace && part === 0 && "opacity-15")}
                    />
                  ) : (
                    <>
                      <path
                        d={bandPath(x1, x2, top1, top2, link.height)}
                        // See-through, so that crossing bands show each other. The outline keeps the edge clear of the page.
                        className={cn(
                          "stroke-1 transition-opacity [fill-opacity:0.5]",
                          fillClass[slot],
                          strokeClass[slot],
                          trace && "opacity-15",
                        )}
                      />
                      {part > 0 && (
                        <path
                          d={bandPath(x1, x2, top1, top2, Math.max(1.5, link.height * Math.min(1, part)))}
                          className={fillClass[slot]}
                        />
                      )}
                    </>
                  )}
                </g>
              );
            })}
          </g>

          {/* The places to point at. Thin bands come last, so that they lie on top of the wide ones, and names on top of all. */}
          {drawn.map((link) => {
            const spot = order.find(({ id }) => id === link.id) as Spot;
            const [x1, x2, top1, top2] = ends(link);
            const conditions = conditionsOf(spot.target);
            // A band of a group of small names has no requests to list. It opens the group instead.
            const group = link.from.folded ? link.from : link.to;
            const { register, guard, href, press, ...rest } = handlers(spot, conditions && hrefFor(conditions), () =>
              toggle(group.column),
            );
            const marked = focused?.keyboard && focused.id === link.id;
            const shape = (
              <>
                <path d={bandPath(x1, x2, top1, top2, link.height)} className="fill-transparent" />
                <path
                  d={threadPath(x1, x2, top1, top2, link.height)}
                  fill="none"
                  strokeWidth={Math.max(reach, Math.min(link.height, 40))}
                  pointerEvents="stroke"
                  className="stroke-transparent"
                />
                {marked && (
                  <>
                    <path
                      d={bandPath(x1, x2, top1 - 2, top2 - 2, link.height + 4)}
                      className="fill-none stroke-foreground stroke-[6px]"
                    />
                    <path
                      d={bandPath(x1, x2, top1 - 2, top2 - 2, link.height + 4)}
                      className="fill-none stroke-signal stroke-[3px]"
                    />
                  </>
                )}
              </>
            );
            const title = describeLink(link, flow);
            return href ? (
              <Link
                key={link.id}
                href={href}
                ref={register}
                aria-label={title}
                className="outline-none"
                onClick={(event) => void guard(event)}
                {...rest}
              >
                {shape}
              </Link>
            ) : (
              // biome-ignore lint/a11y/useSemanticElements: an SVG has no button element.
              <g
                key={link.id}
                role="button"
                ref={register}
                aria-label={`${title}. Press to show each`}
                className="cursor-pointer outline-none"
                onClick={(event) => {
                  if (!guard(event)) press?.();
                }}
                {...rest}
                onKeyDown={(event) => {
                  if (event.key === "Enter" || event.key === " ") {
                    event.preventDefault();
                    press?.();
                  } else rest.onKeyDown(event);
                }}
              >
                {shape}
              </g>
            );
          })}
          {flow.columns.flat().map((node) => {
            const spot = order.find(({ id }) => id === node.id) as Spot;
            const left = x(node.column);
            const middle = y(node.top + node.height / 2);
            // On a wide screen names stand beside their bar. A phone has no room there,
            // so they stand in the gap above it.
            const last = node.column === dimensions.length - 1;
            const before = narrow ? last : node.column === 0;
            const centered = narrow && !last && node.column > 0;
            const labelX = narrow
              ? last
                ? left + bar
                : centered
                  ? left + bar / 2
                  : left
              : before
                ? left - 8
                : left + bar + 8;
            const labelY = narrow ? y(node.top) - 9 : middle;
            const quiet = trace !== undefined && !trace.nodes.has(node.id);
            const label = clip(nameOf(node), letters);
            const labelWidth = label.length * 7.2 + (narrow ? 0 : 44);
            const tall = Math.max(node.height, reach);
            const conditions = conditionsOf(spot.target);
            const { register, guard, href, press, ...rest } = handlers(
              spot,
              conditions && hrefFor(conditions),
              node.folded ? () => toggle(node.column) : undefined,
            );
            const marked = focused?.keyboard && focused.id === node.id;
            // The place to point at covers the bar and its name.
            const area = narrow
              ? {
                  x: before ? labelX - labelWidth : centered ? labelX - labelWidth / 2 : left,
                  y: y(node.top) - gap,
                  width: Math.max(labelWidth, bar),
                  height: node.height + gap,
                }
              : {
                  x: before ? labelX - labelWidth : left,
                  y: middle - tall / 2,
                  width: labelWidth + bar + 8,
                  height: tall,
                };
            const hit = (
              <>
                <rect {...area} className={cn("fill-transparent", marked && "stroke-foreground stroke-[5px]")} />
                {marked && <rect {...area} className="fill-none stroke-signal stroke-[3px]" />}
              </>
            );
            const title = describeNode(node, flow);
            return (
              <g key={node.id}>
                <rect
                  aria-hidden
                  x={left}
                  y={y(node.top)}
                  width={bar}
                  height={node.height}
                  className={cn("transition-opacity", "fill-foreground", quiet && "opacity-25")}
                />
                <text
                  aria-hidden
                  x={labelX}
                  y={labelY}
                  dominantBaseline="central"
                  textAnchor={before ? "end" : centered ? "middle" : "start"}
                  strokeLinejoin="round"
                  className={cn(
                    "pointer-events-none stroke-background stroke-[4px] [paint-order:stroke]",
                    quiet ? "fill-muted-foreground" : "fill-foreground",
                    node.folded && "italic",
                  )}
                >
                  {label}
                  {!narrow && (
                    <tspan className="fill-muted-foreground tabular-nums"> {percent(node.value / flow.total)}</tspan>
                  )}
                </text>
                {href ? (
                  <Link
                    href={href}
                    ref={register}
                    aria-label={title}
                    className="outline-none"
                    onClick={(event) => void guard(event)}
                    {...rest}
                  >
                    {hit}
                  </Link>
                ) : (
                  // biome-ignore lint/a11y/useSemanticElements: an SVG has no button element.
                  <g
                    role="button"
                    ref={register}
                    aria-label={title}
                    aria-expanded={node.folded ? false : undefined}
                    className="cursor-pointer outline-none"
                    onClick={(event) => {
                      if (!guard(event)) press?.();
                    }}
                    {...rest}
                    onKeyDown={(event) => {
                      if (event.key === "Enter" || event.key === " ") {
                        event.preventDefault();
                        press?.();
                      } else rest.onKeyDown(event);
                    }}
                  >
                    {hit}
                  </g>
                )}
              </g>
            );
          })}
        </svg>
      )}

      <div aria-live="polite" className="mt-4 min-h-18 max-w-prose text-pretty sm:min-h-12">
        {active && trace ? (
          <Readout
            target={active.target}
            flow={flow}
            value={trace.value}
            requests={trace.requests}
            href={(() => {
              const conditions = conditionsOf(active.target);
              return conditions && hrefFor(conditions);
            })()}
          />
        ) : (
          <p className="text-muted-foreground">
            Point at a band or a name to follow its money through all three columns. Its color is the line of the model.
            Press it to see the requests.
          </p>
        )}
      </div>
      <ScaleNote flow={flow} scale={scale} />
      {open.size > 0 && (
        <p className="mt-1 text-sm text-muted-foreground">
          {[...open].map((column) => (
            <button key={column} type="button" className="link mr-4 text-foreground" onClick={() => toggle(column)}>
              Fold the small {kinds[column]} again
            </button>
          ))}
        </p>
      )}
    </div>
  );
}

/** Every name and band in the order of the columns, each lane from top to bottom. */
function spotsOf(flow: Flow): Spot[] {
  const spots: Spot[] = [];
  flow.columns.forEach((nodes, column) => {
    for (const node of nodes) {
      spots.push({ id: node.id, lane: column * 2, middle: node.top + node.height / 2, target: { node } });
    }
    const leaving = flow.links
      .filter((link) => link.from.column === column)
      .sort((left, right) => left.fromTop - right.fromTop);
    for (const link of leaving) {
      spots.push({ id: link.id, lane: column * 2 + 1, middle: link.fromTop + link.height / 2, target: { link } });
    }
  });
  return spots;
}

/**
 * Where an arrow key leads. Up and down stay in the column. Left and right
 * follow the money: from a name to its largest band, from a band to the name
 * it ends at.
 */
export function neighbor(spots: Spot[], flow: Flow, from: Spot, key: string): Spot | undefined {
  const lane = spots.filter((spot) => spot.lane === from.lane);
  const index = lane.indexOf(from);
  const byId = (id: string | undefined) => spots.find((spot) => spot.id === id);
  const largest = (links: FlowLink[]) => [...links].sort((left, right) => right.value - left.value)[0]?.id;
  switch (key) {
    case "ArrowUp":
      return lane[index - 1];
    case "ArrowDown":
      return lane[index + 1];
    case "Home":
      return lane[0];
    case "End":
      return lane[lane.length - 1];
    case "ArrowRight":
      if (from.target.link) return byId(from.target.link.to.id);
      return byId(largest(flow.links.filter((link) => link.from === from.target.node)));
    case "ArrowLeft":
      if (from.target.link) return byId(from.target.link.from.id);
      return byId(largest(flow.links.filter((link) => link.to === from.target.node)));
    default:
      return undefined;
  }
}

function describeLink(link: FlowLink, flow: Flow): string {
  return `${nameOf(link.from)} to ${nameOf(link.to)}: ${money(link.value)} in ${count(link.requests)} requests, ${percent(link.value / flow.total)} of the spend`;
}

function describeNode(node: FlowNode, flow: Flow): string {
  const what = titles[node.column].toLowerCase();
  const names = node.folded ? `: ${node.folded.map((name) => name || "unknown").join(", ")}. Press to show each` : "";
  return `${what} ${nameOf(node)}: ${money(node.value)}, ${percent(node.value / flow.total)} of the spend${names}`;
}

function Readout({
  target,
  flow,
  value,
  requests,
  href,
}: {
  target: FlowTarget;
  flow: Flow;
  value: number;
  requests: number;
  href?: string;
}) {
  const figures = (
    <>
      <strong className="font-bold tabular-nums">{money(value)}</strong> in {count(requests)}{" "}
      {requests === 1 ? "request" : "requests"}, {percent(value / flow.total)} of the spend.
    </>
  );
  let lead: ReactNode;
  let rest: ReactNode;
  if (target.link) {
    const { from, to, floored } = target.link;
    lead = (
      <>
        <strong className="font-bold">{nameOf(from)}</strong> to <strong className="font-bold">{nameOf(to)}</strong>:{" "}
      </>
    );
    rest = (
      <>
        {" "}
        That is {percent(value / from.value)} of {nameOf(from)} and {percent(value / to.value)} of {nameOf(to)}.
        {floored && " The band is drawn thicker than it is."}
      </>
    );
  } else {
    const { node } = target;
    const top = (links: FlowLink[]) => [...links].sort((left, right) => right.value - left.value)[0];
    const arriving = top(flow.links.filter((link) => link.to === node));
    const leaving = top(flow.links.filter((link) => link.from === node));
    lead = (
      <>
        <strong className="font-bold">{nameOf(node)}</strong>:{" "}
      </>
    );
    rest = (
      <>
        {arriving && ` ${percent(arriving.value / node.value)} of it came from ${nameOf(arriving.from)}.`}
        {leaving && ` ${percent(leaving.value / node.value)} of it went to ${nameOf(leaving.to)}.`}
        {node.folded && " Press it to show each of them."}
      </>
    );
  }
  return (
    <p>
      {lead}
      {figures}
      {rest}{" "}
      {href && (
        <Link href={href} className="link whitespace-nowrap">
          See the requests
        </Link>
      )}
    </p>
  );
}

/** Says how far the picture can be trusted. A chart that isn't to scale has to say so itself. */
function ScaleNote({ flow, scale }: { flow: Flow; scale: FlowScale }) {
  const floored = flow.links.filter((link) => link.floored).length;
  const thin =
    floored > 0
      ? ` ${floored === 1 ? "One band is" : `${floored} bands are`} thinner than a line at this scale. ${
          floored === 1 ? "It is" : "They are"
        } dashed and drawn ${least} pixels high, so that ${floored === 1 ? "it" : "they"} can still be pointed at.`
      : "";
  return (
    <p className="mt-1 max-w-prose text-sm text-pretty text-muted-foreground">
      {scale === "linear" && <>To scale: a band twice as high is twice the money.{thin}</>}
      {scale === "sqrt" && (
        <>
          <strong className="font-semibold text-foreground">Not to scale.</strong> Heights follow the square root, so a
          band with a hundredth of the money is a tenth as high. Small bands look larger than they are. The numbers are
          exact.{thin}
        </>
      )}
      {scale === "log" && (
        <>
          <strong className="font-semibold text-foreground">Not to scale.</strong> Ten times the money adds the same
          height each time, so small bands look much larger than they are. The numbers are exact.
        </>
      )}
    </p>
  );
}

/** The same money as rows: one for each way from a tool through a model to a provider. */
function PathTable({ rows, hrefFor }: { rows: UsageSummaryRow[]; hrefFor: (conditions: FlowCondition[]) => string }) {
  const sorted = rows.filter((row) => row.costMicros > 0).sort((left, right) => right.costMicros - left.costMicros);
  const total = sorted.reduce((sum, row) => sum + row.costMicros, 0) || 1;
  return (
    <>
      <Table>
        <TableHeader>
          <TableRow>
            {titles.map((title) => (
              <TableHead key={title}>{title}</TableHead>
            ))}
            <TableHead numeric>Cost</TableHead>
            <TableHead numeric>Share</TableHead>
            <TableHead numeric>Requests</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {sorted.slice(0, longestTable).map((row) => (
            <TableRow key={dimensions.map((dimension) => row.key[dimension]).join("|")}>
              <TableCell className="whitespace-nowrap">
                <Link
                  href={hrefFor(dimensions.map((dimension) => ({ dimension, value: row.key[dimension] ?? "" })))}
                  className="font-semibold after:absolute after:inset-0"
                >
                  {row.key.client || "unknown"}
                </Link>
              </TableCell>
              <TableCell>
                <ModelName model={row.key.model} />
              </TableCell>
              <TableCell className="whitespace-nowrap">{row.key.upstream || "unknown"}</TableCell>
              <TableCell numeric>
                <Money micros={row.costMicros} />
              </TableCell>
              <TableCell numeric className="text-muted-foreground">
                {percent(row.costMicros / total)}
              </TableCell>
              <TableCell numeric>{count(row.requests)}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      {sorted.length > longestTable && (
        <p className="pt-3 text-muted-foreground">
          The {longestTable} most expensive of {sorted.length} ways.
        </p>
      )}
    </>
  );
}

function clip(text: string, length: number): string {
  return text.length > length ? `${text.slice(0, length - 1)}…` : text;
}
