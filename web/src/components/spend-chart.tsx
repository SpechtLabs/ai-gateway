"use client";

import { type KeyboardEvent, type PointerEvent, useState } from "react";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Money } from "@/components/values";
import type { UsageSummaryRow } from "@/lib/api/types.gen";
import { dayLabel, money, shortMoney } from "@/lib/format";
import { backgroundClass, fillClass, type ModelLine, modelLine, modelLines } from "@/lib/model-lines";
import { useWidth } from "@/lib/use-width";
import { cn } from "@/lib/utils";

const height = 240;
const top = 8;
const axisHeight = 22;
const axisWidth = 48;
const gap = 2;

interface Day {
  day: string;
  total: number;
  /** Cost by slot of the model line. */
  costs: Map<number, number>;
}

/** Rows grouped by day and model, as one stack per day. */
/** The room a label such as "20 Dec" takes, in pixels. */
const labelWidth = 46;

export function toDays(rows: UsageSummaryRow[], days: string[]): Day[] {
  const byDay = new Map(days.map((day): [string, Day] => [day, { day, total: 0, costs: new Map() }]));
  for (const row of rows) {
    const entry = byDay.get(row.key.day);
    if (!entry) continue;
    const { slot } = modelLine(row.key.model);
    entry.total += row.costMicros;
    entry.costs.set(slot, (entry.costs.get(slot) ?? 0) + row.costMicros);
  }
  return [...byDay.values()];
}

/** Round numbers from zero to at least the highest value, in three to five steps. */
export function axisTicks(highest: number): number[] {
  if (highest <= 0) return [0];
  const rough = highest / 4;
  const power = 10 ** Math.floor(Math.log10(rough));
  const step = Math.max(1, (([1, 2, 2.5, 5].find((factor) => factor * power >= rough) ?? 10) as number) * power);
  return Array.from({ length: Math.ceil(highest / step) + 1 }, (_, index) => Math.round(index * step));
}

export function SpendChart(props: { rows: UsageSummaryRow[]; days: string[]; asTable: boolean }) {
  const days = toDays(props.rows, props.days);
  const lines = modelLines.filter((line) => days.some((day) => day.costs.has(line.slot)));
  if (props.asTable) return <DayTable days={days} lines={lines} />;
  return (
    <>
      <ul className="mb-3 flex flex-wrap gap-x-5 gap-y-1 text-sm">
        {lines.map((line) => (
          <li key={line.id} className="flex items-center gap-2">
            <span aria-hidden className={cn("size-2.5 rounded-full", backgroundClass[line.slot])} />
            {line.label}
          </li>
        ))}
      </ul>
      <Columns days={days} lines={lines} />
    </>
  );
}

function Columns({ days, lines }: { days: Day[]; lines: ModelLine[] }) {
  const [frame, width] = useWidth();
  const [active, setActive] = useState<number>();

  const ticks = axisTicks(Math.max(...days.map((day) => day.total)));
  const highest = ticks[ticks.length - 1] || 1;
  const plotHeight = height - top - axisHeight;
  const band = Math.max(0, (width - axisWidth) / days.length);
  const barWidth = Math.max(1, Math.min(32, band - gap));
  const y = (micros: number) => top + plotHeight * (1 - micros / highest);
  // Labels need about 50 pixels each.
  const labelEvery = Math.max(1, Math.ceil(50 / Math.max(band, 1)));

  const onPointerMove = (event: PointerEvent<HTMLDivElement>) => {
    const x = event.clientX - event.currentTarget.getBoundingClientRect().left - axisWidth;
    setActive(x < 0 ? undefined : Math.min(days.length - 1, Math.floor(x / band)));
  };
  const onKeyDown = (event: KeyboardEvent) => {
    const current = active ?? days.length - 1;
    const target = { ArrowLeft: current - 1, ArrowRight: current + 1, Home: 0, End: days.length - 1 }[event.key];
    if (target === undefined) return;
    event.preventDefault();
    setActive(Math.min(days.length - 1, Math.max(0, target)));
  };

  const shown = days[active ?? days.length - 1];

  return (
    <div
      ref={frame}
      role="slider"
      tabIndex={0}
      aria-label="Spend per day"
      aria-orientation="horizontal"
      aria-valuemin={0}
      aria-valuemax={days.length - 1}
      aria-valuenow={active ?? days.length - 1}
      aria-valuetext={describe(shown, lines)}
      className="relative"
      onPointerMove={onPointerMove}
      onPointerLeave={() => setActive(undefined)}
      onKeyDown={onKeyDown}
      onFocus={(event) => event.currentTarget.matches(":focus-visible") && setActive(days.length - 1)}
      onBlur={() => setActive(undefined)}
    >
      <svg aria-hidden width={width} height={height} className="block overflow-visible">
        {ticks.map((tick) => (
          <g key={tick}>
            <line
              x1={axisWidth}
              x2={width}
              y1={Math.round(y(tick)) + 0.5}
              y2={Math.round(y(tick)) + 0.5}
              className={tick === 0 ? "stroke-foreground" : "stroke-border"}
            />
            <text
              x={axisWidth - 8}
              y={y(tick)}
              dy="0.32em"
              textAnchor="end"
              className="fill-muted-foreground text-xs tabular-nums"
            >
              {shortMoney(tick)}
            </text>
          </g>
        ))}
        {width > 0 &&
          days.map((day, index) => {
            const x = axisWidth + band * index + (band - barWidth) / 2;
            return (
              <g key={day.day}>
                {index === active && (
                  <rect x={axisWidth + band * index} y={top} width={band} height={plotHeight} className="fill-muted" />
                )}
                <Stack day={day} x={x} width={barWidth} y={y} />
                {(days.length - 1 - index) % labelEvery === 0 &&
                  // A label that would run into the last one, which ends at the edge, is left out.
                  !(
                    band < labelWidth &&
                    index < days.length - 1 &&
                    axisWidth + band * (index + 0.5) + labelWidth / 2 > width - labelWidth - 6
                  ) && (
                    <text
                      // The last label would stick out of a narrow chart, so it ends where the chart ends.
                      x={index === days.length - 1 && band < labelWidth ? width : axisWidth + band * (index + 0.5)}
                      y={height - 5}
                      textAnchor={index === days.length - 1 && band < labelWidth ? "end" : "middle"}
                      className="fill-muted-foreground text-xs"
                    >
                      {dayLabel(day.day)}
                    </text>
                  )}
              </g>
            );
          })}
      </svg>
      {active !== undefined && (
        <Readout day={days[active]} lines={lines} x={axisWidth + band * (active + 0.5)} width={width} />
      )}
    </div>
  );
}

function describe(day: Day, lines: ModelLine[]): string {
  const parts = lines
    .filter(({ slot }) => day.costs.get(slot))
    .map(({ slot, label }) => `${label} ${money(day.costs.get(slot) ?? 0)}`);
  return `${dayLabel(day.day)}: ${money(day.total)}${parts.length ? `. ${parts.join(", ")}` : ""}`;
}

/** One day. Only the top of the stack is round, the rest stands on what is below. */
function Stack({ day, x, width, y }: { day: Day; x: number; width: number; y: (micros: number) => number }) {
  const slots = modelLines.map(({ slot }) => slot).filter((slot) => day.costs.get(slot));
  let below = 0;
  return slots.map((slot, index) => {
    const bottom = y(below) - (index > 0 ? gap : 0);
    below += day.costs.get(slot) ?? 0;
    const tall = Math.max(0.5, bottom - y(below));
    const radius = 0;
    const path = `M${x},${bottom}v${radius - tall}q0,${-radius} ${radius},${-radius}h${width - 2 * radius}q${radius},0 ${radius},${radius}v${tall - radius}z`;
    return <path key={slot} d={path} className={fillClass[slot]} />;
  });
}

function Readout({ day, lines, x, width }: { day: Day; lines: ModelLine[]; x: number; width: number }) {
  const left = x < width / 2;
  return (
    <div
      className="pointer-events-none absolute top-0 z-10 min-w-44 rounded-sm border border-foreground bg-popover px-3 py-2 text-sm shadow-[0_8px_24px_rgb(0_0_0/0.18)]"
      style={left ? { left: x + 16 } : { right: width - x + 16 }}
    >
      <p className="flex justify-between gap-4">
        <span className="text-muted-foreground">{dayLabel(day.day)}</span>
        <Money micros={day.total} className="font-bold tabular-nums" />
      </p>
      {lines
        .filter(({ slot }) => day.costs.get(slot))
        .reverse()
        .map(({ id, slot, label }) => (
          <p key={id} className="flex items-center gap-2">
            <span className={cn("size-2 rounded-full", backgroundClass[slot])} />
            <span className="mr-4 text-muted-foreground">{label}</span>
            <Money micros={day.costs.get(slot) ?? 0} className="ml-auto tabular-nums" />
          </p>
        ))}
    </div>
  );
}

function DayTable({ days, lines }: { days: Day[]; lines: ModelLine[] }) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Day (UTC)</TableHead>
          {lines.map((line) => (
            <TableHead key={line.id} numeric>
              {line.label}
            </TableHead>
          ))}
          <TableHead numeric>Total</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {[...days].reverse().map((day) => (
          <TableRow key={day.day}>
            <TableCell className="whitespace-nowrap">{dayLabel(day.day)}</TableCell>
            {lines.map((line) => (
              <TableCell key={line.id} numeric>
                <Money micros={day.costs.get(line.slot) ?? 0} />
              </TableCell>
            ))}
            <TableCell numeric>
              <Money micros={day.total} />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
