"use client";

import Link from "next/link";
import { type KeyboardEvent, useId, useMemo, useRef, useState } from "react";
import { Segmented } from "@/components/segmented";
import { Section } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ModelName, Money } from "@/components/values";
import type { UsageSummaryRow } from "@/lib/api/types.gen";
import { count, money, percent } from "@/lib/format";
import { backgroundClass, fillClass, modelLine } from "@/lib/model-lines";
import {
  type Arc,
  arcCenter,
  arcPath,
  arcsOf,
  buildTree,
  inside,
  type Level,
  labelFits,
  outward,
  pathOf,
  ringRadii,
  type Slice,
} from "@/lib/sunburst";
import { useUrlState } from "@/lib/url-state";
import { useWidth } from "@/lib/use-width";
import { cn } from "@/lib/utils";

const person: Level = {
  kind: "person",
  plural: "people",
  key: (row) => row.key.user ?? "",
  label: (row) => row.key.userName ?? "",
  property: "user",
};
const model: Level = {
  kind: "model",
  plural: "models",
  key: (row) => row.key.model ?? "",
  property: "model",
  model: (row) => row.key.model ?? "",
};
const line: Level = {
  kind: "line of models",
  plural: "lines of models",
  key: (row) => modelLine(row.key.model ?? "").label,
  model: (row) => row.key.model ?? "",
};

const orders = [
  { value: "people", label: "People, then models" },
  { value: "models", label: "Models, then people" },
] as const;
const levelsOf = { people: [person, model], models: [line, model, person] };

/**
 * A slice narrower than this share of the circle is folded into a group with
 * its small neighbors. The inner ring is the list beside the chart, so it
 * stays short. Further out an arc is longer for the same angle.
 */
const narrowest = (ring: number) => (ring === 1 ? 0.025 : 0.007);
const longestTable = 100;

export type SliceCondition = { dimension: string; value: string };

/**
 * Who spent the money and on which models, as rings around a middle. A slice
 * opens when it is pressed, and the list beside the rings names what they
 * show. `hrefFor` builds the address of the requests behind a slice.
 */
export function SpendRings({
  rows,
  others,
  hrefFor,
}: {
  rows: UsageSummaryRow[];
  /** How many people the rows without a person stand for, when the gateway named only the largest. */
  others?: number;
  hrefFor: (conditions: SliceCondition[]) => string;
}) {
  const [orderValue, setOrder] = useUrlState("rings", "people");
  const order = orders.find(({ value }) => value === orderValue)?.value ?? "people";
  const [asTable, setAsTable] = useState(false);
  return (
    <Section
      title="Who spent it, and on what"
      description={
        order === "people"
          ? "The inner ring is the people, the outer ring the models each of them used."
          : "The inner ring is the lines of models, then each model, then the people who used it."
      }
      aside={
        <>
          {!asTable && <Segmented label="Order of the rings" value={order} options={orders} onChange={setOrder} />}
          <Button variant="outline" size="sm" onClick={() => setAsTable(!asTable)}>
            {asTable ? "Show the chart" : "Show as a table"}
          </Button>
        </>
      }
    >
      {asTable ? (
        <PairTable rows={rows} others={others} hrefFor={hrefFor} />
      ) : (
        // A new order is a new tree, so what was opened in the old one is forgotten.
        <Rings key={order} rows={rows} others={others} levels={levelsOf[order]} hrefFor={hrefFor} />
      )}
    </Section>
  );
}

function hrefOf(slice: Slice, hrefFor: (conditions: SliceCondition[]) => string): string | undefined {
  const path = pathOf(slice);
  // A group and the unnamed rest have no filter that finds exactly their requests.
  if (path.some((step) => step.members || step.rest)) return undefined;
  const conditions = path.flatMap(({ property, key }) => (property ? [{ dimension: property, value: key }] : []));
  // Nothing to filter by would list every request, which isn't what the slice shows.
  return conditions.length > 0 && path.at(-1)?.property ? hrefFor(conditions) : undefined;
}

function nameOf(slice: Slice): string {
  // "Smaller people" would be about their height.
  if (slice.members) {
    return slice.plural === "people"
      ? `${slice.members.length} people who spent less`
      : `${slice.members.length} smaller ${slice.plural}`;
  }
  return slice.stands ? `${count(slice.stands)} ${slice.label}` : slice.label;
}

/** Drawn with stripes: stands for several, not for one. */
const striped = (slice: Slice) => Boolean(slice.members || slice.rest);

function Rings({
  rows,
  others,
  levels,
  hrefFor,
}: {
  rows: UsageSummaryRow[];
  others?: number;
  levels: Level[];
  hrefFor: (conditions: SliceCondition[]) => string;
}) {
  const [frame, width] = useWidth();
  const tree = useMemo(
    () => buildTree(rows, levels, "Everyone", { property: "user", count: others }),
    [rows, levels, others],
  );
  // The slices that were opened, as their ids, so that new numbers keep the place.
  const [trail, setTrail] = useState<string[]>([]);
  const [hovered, setHovered] = useState<string>();
  const [focused, setFocused] = useState<{ id: string; keyboard: boolean }>();
  const [current, setCurrent] = useState<string>();
  const marks = useRef(new Map<string, SVGGElement>());
  const hatch = useId();

  const opened = useMemo(() => {
    const steps: Slice[] = [];
    let at = tree;
    for (const id of trail) {
      const next = arcsOf(at, 1, narrowest).find((arc) => arc.slice.id === id)?.slice;
      if (!next) break;
      steps.push(next);
      at = next;
    }
    return steps;
  }, [tree, trail]);
  const root = opened.at(-1) ?? tree;
  const named = useMemo(() => new Set(rows.map((row) => row.key.user).filter(Boolean)).size, [rows]);
  const unnamed = rows.some((row) => !row.key.user && row.costMicros > 0);
  const arcs = useMemo(() => arcsOf(root, 3, narrowest), [root]);

  if (tree.value === 0) return <p className="text-muted-foreground">Nothing was spent in this time.</p>;

  const rings = Math.max(1, ...arcs.map((arc) => arc.ring));
  const size = Math.min(width, 400);
  const radius = size / 2 - 3;
  const radii = ringRadii(radius * 0.3, radius, rings);
  const first = arcs.filter((arc) => arc.ring === 1);
  const activeId = hovered ?? focused?.id;
  const active = arcs.find((arc) => arc.slice.id === activeId);
  const related = (arc: Arc) => !active || isAbove(arc, active) || isAbove(active, arc);
  const tabStop = arcs.some((arc) => arc.slice.id === current) ? current : first[0]?.slice.id;

  const open = (slice: Slice) => {
    if (inside(slice).length === 0) return false;
    setTrail([...trail, slice.id]);
    setHovered(undefined);
    return true;
  };
  const back = () => setTrail(trail.slice(0, -1));

  const onKeyDown = (event: KeyboardEvent, arc: Arc) => {
    if (event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      // The slice that was opened is gone, so the focus moves to the first of its parts.
      if (open(arc.slice)) setCurrent(undefined);
      return;
    }
    if (event.key === "Escape" || event.key === "Backspace") {
      if (trail.length > 0) back();
      return;
    }
    const next = neighborArc(arcs, arc, event.key);
    if (!next) return;
    event.preventDefault();
    setCurrent(next.slice.id);
    marks.current.get(next.slice.id)?.focus();
  };

  return (
    <div ref={frame} className="grid items-start gap-x-12 gap-y-6 lg:grid-cols-[25rem_minmax(0,1fr)]">
      {width > 0 && (
        <svg
          // biome-ignore lint/a11y/noNoninteractiveElementToInteractiveRole: slices form a tree, and HTML has no element for one.
          role="tree"
          aria-label="Spend as rings. Right goes outward, left inward, up and down around the ring. Enter opens a slice."
          width={size}
          height={size}
          viewBox={`${-size / 2} ${-size / 2} ${size} ${size}`}
          className="block text-[0.8125rem] max-lg:mx-auto"
        >
          <defs>
            <pattern id={hatch} width="5" height="5" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
              <rect width="5" height="5" className="fill-muted" />
              <line y2="5" className="stroke-input" strokeWidth="1.5" />
            </pattern>
          </defs>
          {arcs.map((arc) => {
            const { slice, ring, start, end } = arc;
            const [inner, outer] = [radii[ring - 1], radii[ring]];
            const isActive = active === arc;
            const colored = slice.model !== undefined && !striped(slice);
            const marked = focused?.keyboard && focused.id === slice.id;
            return (
              <g
                key={slice.id}
                role="treeitem"
                aria-level={ring}
                aria-selected={isActive}
                aria-label={describe(slice, root)}
                tabIndex={slice.id === tabStop ? 0 : -1}
                ref={(element) => {
                  if (element) marks.current.set(slice.id, element);
                  else marks.current.delete(slice.id);
                }}
                className={cn("outline-none", inside(slice).length > 0 && "cursor-pointer")}
                onPointerEnter={(event) => event.pointerType !== "touch" && setHovered(slice.id)}
                onPointerLeave={() => setHovered(undefined)}
                onFocus={(event) => {
                  setCurrent(slice.id);
                  setFocused({ id: slice.id, keyboard: event.currentTarget.matches(":focus-visible") });
                }}
                onBlur={() => setFocused(undefined)}
                onClick={() => open(slice)}
                onKeyDown={(event) => onKeyDown(event, arc)}
              >
                <path
                  d={arcPath(inner, outer, start, end)}
                  fill={striped(slice) ? `url(#${hatch})` : undefined}
                  className={cn(
                    "stroke-background stroke-[1.5px] transition-opacity",
                    !striped(slice) && (colored ? fillClass[modelLine(slice.model ?? "").slot] : "fill-input"),
                    !colored && !striped(slice) && isActive && "fill-foreground",
                    !related(arc) && "opacity-30",
                  )}
                />
                {marked && (
                  <>
                    <path d={arcPath(inner, outer, start, end)} className="fill-none stroke-foreground stroke-[6px]" />
                    <path d={arcPath(inner, outer, start, end)} className="fill-none stroke-signal stroke-[3px]" />
                  </>
                )}
              </g>
            );
          })}
          {/* Names come last, so that no slice of the next ring covers one. */}
          {first.map(({ slice, start, end }) => {
            const [inner, outer] = [radii[0], radii[1]];
            const label = clip(nameOf(slice), 16);
            const [labelX, labelY] = arcCenter(inner, outer, start, end);
            if (!labelFits(label.length * 7.4, inner, outer, start, end)) return null;
            return (
              <text
                key={slice.id}
                aria-hidden
                x={labelX}
                y={labelY}
                textAnchor="middle"
                dominantBaseline="central"
                strokeLinejoin="round"
                // The outline in the color of the page keeps a name readable on every slice, also on a dimmed one.
                className="pointer-events-none fill-foreground stroke-background stroke-[3px] font-semibold [paint-order:stroke]"
              >
                {label}
              </text>
            );
          })}
          <Middle root={root} active={active?.slice} radius={radii[0]} back={trail.length > 0 ? back : undefined} />
        </svg>
      )}

      <div className="min-w-0">
        <Trail tree={tree} opened={opened} onChoose={(steps) => setTrail(trail.slice(0, steps))} />
        <ul className="border-t-2 border-foreground">
          {first.map((arc) => (
            <Row
              key={arc.slice.id}
              slice={arc.slice}
              root={root}
              // The longest bar is the largest slice with a name. The rest has no bar.
              highest={Math.max(0, ...first.filter((arc) => !arc.slice.rest).map((arc) => arc.slice.value))}
              quiet={!related(arc)}
              href={hrefOf(arc.slice, hrefFor)}
              onOpen={() => open(arc.slice)}
              onPoint={(pointed) => setHovered(pointed ? arc.slice.id : undefined)}
            />
          ))}
        </ul>
        <div aria-live="polite" className="mt-3 min-h-12 max-w-prose text-pretty">
          {active && active.ring > 1 ? (
            <p>
              {pathOf(active.slice)
                .map((step) => nameOf(step))
                .join(", ")}
              : <strong className="font-bold tabular-nums">{money(active.slice.value)}</strong> in{" "}
              {count(active.slice.requests)} requests. That is{" "}
              {active.parent &&
                `${percent(active.slice.value / active.parent.slice.value)} of ${nameOf(active.parent.slice)} and `}
              {percent(active.slice.value / tree.value)} of everything.{" "}
              {hrefOf(active.slice, hrefFor) && (
                <Link href={hrefOf(active.slice, hrefFor) as string} className="link whitespace-nowrap">
                  See the requests
                </Link>
              )}
            </p>
          ) : (
            <p className="text-sm text-muted-foreground">
              Press a slice or a name to open it, and the middle to go back. The rings have the same area, so a slice is
              as large as its share in whichever ring it lies. Striped slices stand for several that are too narrow to
              point at.
              {unnamed &&
                ` Only the ${count(named)} people who spent most are listed by name. The others are added up, so their requests can't be opened from here.`}
            </p>
          )}
        </div>
      </div>
    </div>
  );
}

function isAbove(arc: Arc, below: Arc): boolean {
  for (let at: Arc | undefined = below; at; at = at.parent) if (at === arc) return true;
  return false;
}

/** Where an arrow key leads: around the ring, outward to the largest part, or inward. */
export function neighborArc(arcs: Arc[], from: Arc, key: string): Arc | undefined {
  const ring = arcs.filter((arc) => arc.ring === from.ring);
  const index = ring.indexOf(from);
  switch (key) {
    case "ArrowDown":
      return ring[(index + 1) % ring.length];
    case "ArrowUp":
      return ring[(index - 1 + ring.length) % ring.length];
    case "ArrowRight":
      return arcs.find((arc) => arc.parent === from);
    case "ArrowLeft":
      return from.parent;
    case "Home":
      return ring[0];
    case "End":
      return ring[ring.length - 1];
    default:
      return undefined;
  }
}

function describe(slice: Slice, root: Slice): string {
  const parts = inside(slice).length > 0 ? ". Press Enter to open" : "";
  // "person 2,975 other people" would call the rest one person.
  const kind = slice.rest ? "" : `${slice.kind} `;
  return `${kind}${nameOf(slice)}: ${money(slice.value)}, ${percent(slice.value / (root.value || 1))} of ${root.label}${parts}`;
}

/** The hole in the middle says what the rings add up to, and leads back when a slice is open. */
function Middle({ root, active, radius, back }: { root: Slice; active?: Slice; radius: number; back?: () => void }) {
  const shown = active ?? root;
  const text = (
    <>
      <text y={-9} textAnchor="middle" dominantBaseline="central" className="fill-foreground font-bold">
        {clip(nameOf(shown), Math.floor(radius / 4))}
      </text>
      <text y={10} textAnchor="middle" dominantBaseline="central" className="fill-foreground tabular-nums">
        {money(shown.value)}
      </text>
      {active && (
        <text y={27} textAnchor="middle" dominantBaseline="central" className="fill-muted-foreground tabular-nums">
          {percent(active.value / (root.value || 1))}
        </text>
      )}
    </>
  );
  if (!back) return <g aria-hidden>{text}</g>;
  return (
    // biome-ignore lint/a11y/useSemanticElements: an SVG has no button element.
    <g
      role="button"
      tabIndex={0}
      aria-label={`Back from ${nameOf(root)}`}
      className="group cursor-pointer outline-none"
      onClick={back}
      onKeyDown={(event) => {
        if (event.key !== "Enter" && event.key !== " ") return;
        event.preventDefault();
        back();
      }}
    >
      <circle
        r={radius - 4}
        className="fill-background stroke-transparent stroke-[3px] group-hover:fill-muted group-focus-visible:stroke-signal"
      />
      {text}
      {!active && (
        <text y={27} textAnchor="middle" dominantBaseline="central" className="fill-muted-foreground underline">
          Back
        </text>
      )}
    </g>
  );
}

/** Where the rings are in the tree, as names to go back to. */
function Trail({ tree, opened, onChoose }: { tree: Slice; opened: Slice[]; onChoose: (steps: number) => void }) {
  const steps = [tree, ...opened];
  return (
    <p className="mb-2 flex flex-wrap items-baseline gap-x-2 font-bold">
      {steps.map((step, index) => (
        <span key={step.id} className="flex items-baseline gap-x-2">
          {index > 0 && (
            <span aria-hidden className="font-normal text-muted-foreground">
              /
            </span>
          )}
          {index < steps.length - 1 ? (
            <button type="button" className="link font-normal" onClick={() => onChoose(index)}>
              {nameOf(step)}
            </button>
          ) : (
            <span>{nameOf(step)}</span>
          )}
        </span>
      ))}
      <span className="ml-auto font-normal tabular-nums">
        <Money micros={steps[steps.length - 1].value} />
      </span>
    </p>
  );
}

function Row({
  slice,
  root,
  highest,
  quiet,
  href,
  onOpen,
  onPoint,
}: {
  slice: Slice;
  root: Slice;
  highest: number;
  quiet: boolean;
  href?: string;
  onOpen: () => void;
  onPoint: (pointed: boolean) => void;
}) {
  const colored = slice.model !== undefined && !striped(slice);
  const opens = inside(slice).length > 0;
  const parts = outward(slice);
  const name = colored && slice.kind === "model" ? <ModelName model={slice.label} /> : nameOf(slice);
  return (
    <li
      className={cn(
        "grid grid-cols-[minmax(0,1fr)_auto_2.5rem_auto] items-center gap-x-3 border-b py-2 sm:grid-cols-[minmax(0,14rem)_minmax(0,1fr)_auto_3rem_auto] sm:gap-x-4",
      )}
      onPointerEnter={() => onPoint(true)}
      onPointerLeave={() => onPoint(false)}
    >
      {opens ? (
        <button
          type="button"
          className="truncate text-left font-semibold hover:underline"
          onClick={onOpen}
          onFocus={() => onPoint(true)}
          onBlur={() => onPoint(false)}
        >
          {name}
        </button>
      ) : (
        <span className="truncate font-semibold">{name}</span>
      )}
      {slice.rest ? (
        // Many people as one bar would dwarf every person with a name.
        <span className="text-sm text-muted-foreground max-sm:hidden">added up, not listed by name</span>
      ) : (
        /* The bar is the slice unrolled: as long as its share, and split like the ring outside it. */
        <span
          aria-hidden
          // Only the bar steps back while another slice is pointed at. The words stay readable.
          className={cn("flex h-2.5 gap-0.5 transition-opacity max-sm:hidden", quiet && "opacity-40")}
          style={{ width: `${(slice.value / (highest || 1)) * 100}%` }}
        >
          {(parts.length > 0 ? parts : [slice]).map((part) => (
            <span
              key={part.id}
              className={cn(
                "block h-full min-w-px",
                striped(part)
                  ? "hatched opacity-60"
                  : part.model !== undefined
                    ? backgroundClass[modelLine(part.model).slot]
                    : "bg-foreground",
              )}
              style={{ flexGrow: part.value, flexBasis: 0 }}
            />
          ))}
        </span>
      )}
      <Money micros={slice.value} className="text-right tabular-nums" />
      <span className="text-right text-muted-foreground tabular-nums">{percent(slice.value / (root.value || 1))}</span>
      <span className="text-sm">
        {href ? (
          <Link href={href} className="link">
            Requests
          </Link>
        ) : (
          <span className="invisible">Requests</span>
        )}
      </span>
    </li>
  );
}

/** The same money as rows: one for each person and model. */
function PairTable({
  rows,
  others,
  hrefFor,
}: {
  rows: UsageSummaryRow[];
  others?: number;
  hrefFor: (conditions: SliceCondition[]) => string;
}) {
  const sorted = rows.filter((row) => row.costMicros > 0).sort((left, right) => right.costMicros - left.costMicros);
  const total = sorted.reduce((sum, row) => sum + row.costMicros, 0) || 1;
  return (
    <>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Person</TableHead>
            <TableHead>Model</TableHead>
            <TableHead numeric>Cost</TableHead>
            <TableHead numeric>Share</TableHead>
            <TableHead numeric>Requests</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {sorted.slice(0, longestTable).map((row) => (
            <TableRow key={`${row.key.user}|${row.key.model}`}>
              <TableCell className="whitespace-nowrap">
                {row.key.user ? (
                  <Link
                    href={hrefFor([
                      { dimension: "user", value: row.key.user },
                      { dimension: "model", value: row.key.model ?? "" },
                    ])}
                    className="font-semibold after:absolute after:inset-0"
                  >
                    {row.key.userName || row.key.user}
                  </Link>
                ) : (
                  <span className="font-semibold">{others ? `${count(others)} other people` : "other people"}</span>
                )}
              </TableCell>
              <TableCell>
                <ModelName model={row.key.model} />
              </TableCell>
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
          The {longestTable} most expensive of {sorted.length} pairs of a person and a model.
        </p>
      )}
    </>
  );
}

function clip(text: string, length: number): string {
  return text.length > length ? `${text.slice(0, Math.max(1, length - 1))}…` : text;
}
