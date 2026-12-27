"use client";

import Link from "next/link";
import { type KeyboardEvent, type PointerEvent, type ReactNode, useId } from "react";
import { Figure } from "@/components/states";
import { ModelName } from "@/components/values";
import type { Break, Failover, HealthReport } from "@/lib/api/types.gen";
import { both, during, equals, quote } from "@/lib/filter/language";
import { count, duration, moment, percent, timeOfDay } from "@/lib/format";
import type { FailureKind, Side } from "@/lib/health";
import {
  failedOf,
  fewestToJudge,
  kindWords,
  mainKind,
  refusalReason,
  refusedOf,
  type Step,
  sides,
  sideWords,
  stepsOf,
  sumSteps,
  type Verdict,
} from "@/lib/health";
import { backgroundClass, modelLine } from "@/lib/model-lines";
import { searchHref } from "@/lib/navigation";
import { useWidth } from "@/lib/use-width";
import { cn } from "@/lib/utils";

/** The fill of each side. Red is the gateway's own, because that is the one to act on. */
const sideFill: Record<Side, string> = {
  gateway: "fill-critical-fill",
  provider: "fill-warning-fill",
  rule: "fill-foreground",
  request: "",
};
const sideSwatch: Record<Side, string> = {
  gateway: "bg-critical-fill",
  provider: "bg-warning-fill",
  rule: "bg-foreground",
  request: "hatched",
};

/** Which step is pointed at and which one was pressed, shared by every strip on the page. */
export interface Pick {
  at?: number;
  picked?: number;
  point: (index?: number) => void;
  press: (index: number) => void;
}

function stepSpan(report: HealthReport, step: Step): [string, string] {
  return [new Date(step.start).toISOString(), new Date(step.start + report.stepSeconds * 1_000).toISOString()];
}

/** The requests of a side, in the whole report or in one step of it. */
function sideHref(report: HealthReport, side: Side, step?: Step): string {
  const [from, to] = step ? stepSpan(report, step) : [report.from, report.to];
  return searchHref(both(equals("side", side), during(from, to)), "all");
}

/** The requests that a provider failed, also the ones another provider made up for. */
function providerHref(report: HealthReport, upstream: string, step?: Step): string {
  const [from, to] = step ? stepSpan(report, step) : [report.from, report.to];
  return searchHref(both(`${quote(upstream)} in tried`, "attempts > 1 || error", during(from, to)), "all");
}

function label(report: HealthReport, step: Step, now: number): string {
  const end = step.start + report.stepSeconds * 1_000;
  const start = new Date(step.start).toISOString();
  return `${report.stepSeconds >= 3_600 ? moment(start, now) : timeOfDay(step.start)} to ${timeOfDay(end)}`;
}

/** The answer in a sentence: how much failed, and on whose side. */
export function VerdictSentence({ verdict, span, now }: { verdict: Verdict; span: string; now: number }) {
  const failed = sides.reduce((sum, side) => sum + verdict.failed[side], 0);
  if (verdict.requests === 0) {
    return (
      <div className="max-w-4xl space-y-2">
        <p className="text-xl font-semibold">
          {verdict.refused > 0 ? `No request was served in ${span}.` : `No requests came in ${span}.`}
        </p>
        <RefusedSentence verdict={verdict} />
        <p>
          So there is nothing to judge the providers by. Choose a longer time above, or see{" "}
          <Link href="/connect" className="link">
            Connect
          </Link>{" "}
          for how to send the first request.
        </p>
      </div>
    );
  }
  const intended = verdict.failed.rule + verdict.failed.request;
  const { worst } = verdict;
  return (
    <div className="max-w-4xl space-y-2 text-xl leading-snug font-semibold text-pretty">
      <p>
        {failed === 0 ? (
          <>
            All <Figure>{count(verdict.requests)}</Figure> requests of {span} worked.
          </>
        ) : (
          <>
            In {span} <Figure>{count(failed)}</Figure> of <Figure>{count(verdict.requests)}</Figure> requests failed,
            which is {percent(failed / verdict.requests)}.{" "}
            {verdict.failed.gateway === 0 ? (
              "None of them failed inside the gateway."
            ) : (
              <>
                <Figure>{count(verdict.failed.gateway)}</Figure> failed inside the gateway, which is yours to fix.
              </>
            )}{" "}
            {verdict.failed.provider > 0 && (
              <>
                <Figure>{count(verdict.failed.provider)}</Figure> failed at a provider.{" "}
              </>
            )}
            {intended > 0 &&
              (intended === failed ? (
                // "The other 2" of 2 would point at requests that aren't there.
                <>
                  {intended === 1 ? "It was" : "They were"} turned away as intended: by a rule such as a budget, or
                  because the request was wrong.
                </>
              ) : (
                <>
                  The other <Figure>{count(intended)}</Figure> {intended === 1 ? "was" : "were"} turned away as
                  intended: by a rule such as a budget, or because the request was wrong.
                </>
              ))}
          </>
        )}
      </p>
      <RefusedSentence verdict={verdict} />
      {worst && (
        <p className="text-base font-normal">
          {worst.upstream} had the most trouble: <Figure>{count(worst.failedAttempts)}</Figure>{" "}
          {worst.failedAttempts === 1 ? "call" : "calls"} to it failed
          {worst.kind && `, most because it ${kindWords[worst.kind]}`}, and the worst of it was between{" "}
          {moment(new Date(worst.from).toISOString(), now)} and {timeOfDay(worst.to)}.{" "}
          {worst.rescued > 0 &&
            (worst.rescued >= worst.failedAttempts
              ? "The gateway made up for all of them by trying again or going to another provider, so nobody got an error. People only waited longer."
              : `The gateway made up for ${count(worst.rescued)} of them by trying again or going to another provider, so people only felt ${count(worst.failedAttempts - worst.rescued)}.`)}
        </p>
      )}
    </div>
  );
}

/** At most this many reasons are spelled out. The rest is one number. */
const mostReasons = 3;

/**
 * What the gateway turned away before it started, and why that can't be
 * opened: such a request leaves a count and nothing else.
 */
function RefusedSentence({ verdict }: { verdict: Verdict }) {
  if (verdict.refused === 0) return null;
  const named = verdict.refusals.slice(0, mostReasons);
  const rest = verdict.refused - named.reduce((sum, { count: own }) => sum + own, 0);
  const one = verdict.refused === 1;
  return (
    <p className="text-base font-normal">
      {verdict.requests > 0 ? "On top of that, the" : "The"} gateway refused <Figure>{count(verdict.refused)}</Figure>{" "}
      {one ? "request" : "requests"} before {one ? "it" : "they"} started
      {named.length > 0 && ": "}
      {named.map(({ code, count: own }, index) => (
        <span key={code}>
          {index > 0 && ", "}
          {count(own)} because {refusalReason(code)}
        </span>
      ))}
      {named.length > 0 && rest > 0 && `, and ${count(rest)} for other reasons`}.{" "}
      <Link href="/sessions?show=refused&scope=all" className="link">
        Read why, one by one
      </Link>
      . The gateway writes down the first six of a person in a minute and counts the rest.
    </p>
  );
}

/** What the colors mean, with the count of each side as a way to its requests. */
export function SideLegend({ report }: { report: HealthReport }) {
  const all = sumSteps(stepsOf(report));
  return (
    <ul className="grid gap-x-10 gap-y-3 sm:grid-cols-2 xl:grid-cols-4">
      {sides.map((side) => (
        <li key={side} className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2">
          <span aria-hidden className={cn("mt-1.5 size-3", sideSwatch[side])} />
          <div>
            <p className="font-bold">
              {sideWords[side].name}{" "}
              {all.failed[side] > 0 ? (
                <Link href={sideHref(report, side)} className="link font-normal tabular-nums">
                  {count(all.failed[side])} {all.failed[side] === 1 ? "request" : "requests"}
                </Link>
              ) : (
                all.refused[side] === 0 && <span className="font-normal text-muted-foreground">none</span>
              )}
              {/* Counted and not kept, so there is nothing to link to. */}
              {all.refused[side] > 0 && (
                <span className="font-normal tabular-nums">
                  {all.failed[side] > 0 && ", "}
                  {count(all.refused[side])} refused
                </span>
              )}
            </p>
            <p className="text-sm text-pretty text-muted-foreground">{sideWords[side].about}</p>
          </div>
        </li>
      ))}
    </ul>
  );
}

/** A refusal by side, in the words of the readout. A provider refuses nothing before a request starts. */
const refusedWords: Record<Side, (count: number) => string> = {
  rule: (own) => `${count(own)} by a rule such as a budget`,
  request: (own) => `${count(own)} because the request was wrong or not signed in`,
  gateway: (own) => `${count(own)} because the gateway couldn't decide`,
  provider: (own) => `${count(own)} at a provider`,
};

interface Layer {
  value: number;
  /** A class for the fill, or "hatch" for stripes. */
  fill: string;
}

/**
 * One row of the timetable. Above the line a bar for each step, as high as
 * its requests. Below the line what failed of them, on a scale of its own:
 * failures are a few in a hundred, and on the scale of the requests they
 * would vanish. A step without requests shows a short dash, because nothing
 * to measure is not the same as healthy.
 */
function Strip({
  steps,
  layersOf,
  totalOf,
  up,
  down,
  upFill = "fill-input",
  pick,
  breaks = [],
  from,
  stepMillis,
  now,
}: {
  steps: Step[];
  layersOf: (step: Step) => Layer[];
  totalOf: (step: Step) => number;
  /** The room above and below the line, in pixels. */
  up: number;
  down: number;
  /** The fill of the bars above the line. */
  upFill?: string;
  pick: Pick;
  breaks?: Break[];
  from: number;
  stepMillis: number;
  now: number;
}) {
  const [frame, width] = useWidth();
  const hatch = useId();
  const highest = Math.max(1, ...steps.map(totalOf));
  const worst = Math.max(1, ...steps.map((step) => layersOf(step).reduce((sum, layer) => sum + layer.value, 0)));
  const band = width / Math.max(1, steps.length);
  const bar = Math.max(1, band - (band > 6 ? 2 : 1));
  const height = up + down;
  const indexAt = (event: { clientX: number; currentTarget: Element }) => {
    const x = event.clientX - event.currentTarget.getBoundingClientRect().left;
    return Math.max(0, Math.min(steps.length - 1, Math.floor(x / band)));
  };
  const xOf = (time: number) => Math.max(0, Math.min(width, ((time - from) / stepMillis) * band));
  return (
    // biome-ignore lint/a11y/noStaticElementInteractions: the slider around the rows does the same with the keyboard.
    // biome-ignore lint/a11y/useKeyWithClickEvents: see above.
    <div
      ref={frame}
      className="min-w-0 cursor-pointer max-md:order-last max-md:col-span-2"
      onPointerMove={(event: PointerEvent<HTMLDivElement>) =>
        event.pointerType !== "touch" && pick.point(indexAt(event))
      }
      onPointerLeave={() => pick.point(undefined)}
      onClick={(event) => pick.press(indexAt(event))}
    >
      <svg aria-hidden width={width} height={height + 9} className="block overflow-visible">
        <defs>
          <pattern id={hatch} width="4" height="4" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
            <line y2="4" className="stroke-warning-fill" strokeWidth="3" />
          </pattern>
          <pattern id={`${hatch}-ink`} width="4" height="4" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
            <line y2="4" className="stroke-foreground" strokeWidth="2" />
          </pattern>
        </defs>
        {width > 0 &&
          steps.map((step, index) => {
            const x = index * band;
            const left = x + (band - bar) / 2;
            const total = totalOf(step);
            const tall = total > 0 ? Math.max(2, (total / highest) * up) : 0;
            let below = up + 1;
            return (
              <g key={step.start}>
                {(index === pick.at || index === pick.picked) && (
                  <rect x={x} y={0} width={band} height={height} className="fill-muted" />
                )}
                {index === pick.picked && (
                  <rect
                    x={x + 0.5}
                    y={-2.5}
                    width={Math.max(1, band - 1)}
                    height={height + 5}
                    className="fill-none stroke-foreground"
                  />
                )}
                {total > 0 ? (
                  <rect x={left} y={up - tall} width={bar} height={tall} className={upFill} />
                ) : (
                  <rect x={x + band * 0.3} y={up - 1} width={band * 0.4} height={1} className="fill-input" />
                )}
                {layersOf(step)
                  .filter((layer) => layer.value > 0)
                  .map((layer) => {
                    // Something that failed always shows, also when it is little.
                    const part = Math.max(3, (layer.value / worst) * (down - 1));
                    const y = below;
                    below += part;
                    return (
                      <rect
                        key={layer.fill}
                        x={left}
                        y={y}
                        width={bar}
                        height={part}
                        fill={
                          layer.fill === "hatch"
                            ? `url(#${hatch})`
                            : layer.fill === "hatch-ink"
                              ? `url(#${hatch}-ink)`
                              : undefined
                        }
                        className={layer.fill.startsWith("hatch") ? undefined : layer.fill}
                      />
                    );
                  })}
              </g>
            );
          })}
        <line x1={0} x2={width} y1={up + 0.5} y2={up + 0.5} className="stroke-foreground" />
        {/* The times a model was taken out here, as a heavy line under the row. */}
        {breaks.map((entry) => {
          const start = xOf(Date.parse(entry.openedAt));
          const end = xOf(Date.parse(entry.closedAt ?? new Date(now).toISOString()));
          return (
            <rect
              key={`${entry.model}-${entry.openedAt}`}
              x={start}
              y={height + 4}
              width={Math.max(4, end - start)}
              height={4}
              className="fill-foreground"
            />
          );
        })}
      </svg>
    </div>
  );
}

/**
 * The timetable: all requests on top, then one row for each provider, on the
 * same clock. Pointing at a column marks it in every row, and pressing it
 * keeps it, so that the sentence below can be read and its links used.
 */
export function Timetable({
  report,
  providers,
  pick,
  now,
  stateOf,
}: {
  report: HealthReport;
  providers: string[];
  pick: Pick;
  now: number;
  stateOf: (upstream: string) => ReactNode;
}) {
  const all = stepsOf(report);
  const from = all[0]?.start ?? Date.parse(report.from);
  const stepMillis = report.stepSeconds * 1_000;
  const shown = pick.at ?? pick.picked;
  const sum = sumSteps(all);
  // On a phone the name and the figures share a line, and the bars get the whole width below them.
  const row = "grid grid-cols-2 items-center gap-x-6 gap-y-2 md:grid-cols-[12rem_minmax(0,1fr)_12rem]";

  const onKeyDown = (event: KeyboardEvent) => {
    const current = pick.picked ?? all.length;
    const target = { ArrowLeft: current - 1, ArrowRight: current + 1, Home: 0, End: all.length - 1 }[event.key];
    if (event.key === "Escape" && pick.picked !== undefined) pick.press(pick.picked);
    if (target === undefined) return;
    event.preventDefault();
    pick.press(Math.max(0, Math.min(all.length - 1, target)));
  };

  return (
    <div>
      <div
        role="slider"
        tabIndex={0}
        aria-label="Time. Left and right choose a stretch of time, Escape goes back to the whole of it."
        aria-orientation="horizontal"
        aria-valuemin={0}
        aria-valuemax={all.length - 1}
        aria-valuenow={pick.picked ?? all.length - 1}
        aria-valuetext={
          pick.picked === undefined
            ? `The whole time: ${count(sum.requests)} requests, ${count(failedOf(sum))} failed`
            : `${label(report, all[pick.picked], now)}: ${count(all[pick.picked].requests)} requests, ${count(failedOf(all[pick.picked]))} failed`
        }
        className="space-y-5"
        onKeyDown={onKeyDown}
      >
        <div className={row}>
          <div>
            <p className="leading-tight font-bold">All requests</p>
            <p className="text-sm text-muted-foreground">as people got them</p>
          </div>
          <Strip
            steps={all}
            up={48}
            down={40}
            totalOf={(step) => step.requests}
            layersOf={(step) =>
              sides.map((side) => ({
                value: step.failed[side],
                fill: side === "request" ? "hatch-ink" : sideFill[side],
              }))
            }
            pick={pick}
            from={from}
            stepMillis={stepMillis}
            now={now}
          />
          <Tally
            lines={[
              `${count(sum.requests)} requests`,
              sum.requests > 0 ? `${count(failedOf(sum))} failed, ${percent(failedOf(sum) / sum.requests)}` : "",
            ]}
          />
        </div>
        {/* An older gateway doesn't count refusals, and then the row would claim there were none. */}
        {report.refusals !== undefined && (
          <div className={row}>
            <div>
              <p className="leading-tight font-bold">Refused</p>
              <p className="text-sm text-muted-foreground">before they started</p>
            </div>
            <Strip
              steps={all}
              up={24}
              down={0}
              upFill="fill-foreground"
              totalOf={refusedOf}
              layersOf={() => []}
              pick={pick}
              from={from}
              stepMillis={stepMillis}
              now={now}
            />
            <Tally
              lines={
                refusedOf(sum) === 0 ? ["none refused"] : [`${count(refusedOf(sum))} refused`, "counted, not kept"]
              }
            />
          </div>
        )}
        {providers.map((upstream) => {
          const steps = stepsOf(report, upstream);
          const total = sumSteps(steps);
          const felt = total.failedAttempts - total.rescued;
          return (
            <div key={upstream} className={row}>
              <div>
                <p className="leading-tight font-bold">{upstream}</p>
                <div className="text-sm">{stateOf(upstream)}</div>
              </div>
              <Strip
                steps={steps}
                up={24}
                down={22}
                totalOf={(step) => step.attempts}
                layersOf={(step) => [
                  { value: step.failedAttempts - step.rescued, fill: sideFill.provider },
                  { value: step.rescued, fill: "hatch" },
                ]}
                pick={pick}
                breaks={report.breaks.filter((entry) => entry.upstream === upstream)}
                from={from}
                stepMillis={stepMillis}
                now={now}
              />
              <Tally
                warn={total.attempts >= fewestToJudge && felt / total.attempts >= 0.05}
                lines={
                  total.attempts === 0
                    ? ["no calls"]
                    : [
                        `${count(total.attempts)} calls`,
                        total.failedAttempts === 0
                          ? "none failed"
                          : `${count(total.failedAttempts)} failed, ${count(total.rescued)} made up for`,
                      ]
                }
              />
            </div>
          );
        })}
        <div className={row} aria-hidden>
          <span className="max-md:hidden" />
          <div className="max-md:col-span-2">
            <Clock steps={all} now={now} long={report.stepSeconds >= 3_600} />
          </div>
        </div>
      </div>

      <p className="mt-4 max-w-prose text-sm text-pretty text-muted-foreground">
        Above each line are the requests, or the calls to that provider. Below it are the ones that failed, drawn
        larger: the two halves and every row have their own height. A short dash is a time without requests.
      </p>
      <ul className="mt-2 flex flex-wrap gap-x-6 gap-y-1 text-sm text-muted-foreground">
        <Key swatch="bg-warning-fill">a call that failed and reached the person</Key>
        <Key swatch="hatched-warning">a call that failed and was made up for</Key>
        <Key swatch="h-1 bg-foreground">a model was passed over here</Key>
      </ul>

      <div aria-live="polite" className="mt-5 min-h-24 border-t pt-3">
        <StepReadout report={report} providers={providers} index={shown} now={now} held={pick.picked !== undefined} />
      </div>
    </div>
  );
}

function Key({ swatch, children }: { swatch: string; children: ReactNode }) {
  return (
    <li className="flex items-center gap-2">
      <span aria-hidden className={cn("inline-block h-2.5 w-3", swatch)} />
      {children}
    </li>
  );
}

function Tally({ lines, warn = false }: { lines: string[]; warn?: boolean }) {
  return (
    <p className="text-sm leading-tight tabular-nums max-md:text-right">
      <span className="font-semibold">{lines[0]}</span>
      {lines[1] && (
        <span className={cn("block", warn ? "font-semibold text-warning" : "text-muted-foreground")}>{lines[1]}</span>
      )}
    </p>
  );
}

/** The times under the rows. About six fit. */
function Clock({ steps, now, long }: { steps: Step[]; now: number; long: boolean }) {
  const every = Math.max(1, Math.round(steps.length / 6));
  return (
    <div className="relative h-5 text-xs text-muted-foreground tabular-nums">
      {steps.map((step, index) =>
        index % every === 0 ? (
          <span
            key={step.start}
            className="absolute top-0 border-l border-input pl-1.5 whitespace-nowrap"
            style={{ left: `${(index / steps.length) * 100}%` }}
          >
            {long ? moment(new Date(step.start).toISOString(), now) : timeOfDay(step.start)}
          </span>
        ) : null,
      )}
    </div>
  );
}

/** What happened in the step that is pointed at, or in the whole time, with ways to the requests. */
function StepReadout({
  report,
  providers,
  index,
  now,
  held,
}: {
  report: HealthReport;
  providers: string[];
  index?: number;
  now: number;
  held: boolean;
}) {
  const all = stepsOf(report);
  const step = index === undefined ? undefined : all[index];
  const sum = step ?? sumSteps(all);
  const failed = failedOf(sum);
  const troubled = providers
    .map((upstream) => {
      const steps = stepsOf(report, upstream);
      return { upstream, sum: index === undefined ? sumSteps(steps) : steps[index] };
    })
    .filter((entry) => entry.sum && entry.sum.failedAttempts > 0);
  return (
    <div className="max-w-4xl space-y-1 text-pretty">
      <p>
        <strong className="font-bold">{step ? label(report, step, now) : "The whole time"}:</strong>{" "}
        {sum.requests === 0 ? (
          "no requests."
        ) : (
          <>
            {count(sum.requests)} {sum.requests === 1 ? "request" : "requests"},{" "}
            {failed === 0 ? "none failed." : `${count(failed)} failed: `}
            {sides
              .filter((side) => sum.failed[side] > 0)
              .map((side, position, list) => (
                <span key={side}>
                  <Link href={sideHref(report, side, step)} className="link">
                    {sideWords[side].counted(sum.failed[side])}
                  </Link>
                  {position < list.length - 1 ? ", " : "."}
                </span>
              ))}
          </>
        )}
      </p>
      {refusedOf(sum) > 0 && (
        <p>
          {count(refusedOf(sum))} more {refusedOf(sum) === 1 ? "was" : "were"} refused before{" "}
          {refusedOf(sum) === 1 ? "it" : "they"} started:{" "}
          {sides
            .filter((side) => sum.refused[side] > 0)
            .map((side) => refusedWords[side](sum.refused[side]))
            .join(", ")}
          . They are counted and not kept, so there is no list of them.
        </p>
      )}
      {troubled.map(({ upstream, sum: own }) => {
        const kind = mainKind(own.kinds);
        return (
          <p key={upstream}>
            {upstream}: {count(own.failedAttempts)} of {count(own.attempts)} calls failed
            {kind && `, most because it ${kindWords[kind]}`}.{" "}
            {own.rescued > 0 && `The gateway made up for ${count(own.rescued)}. `}
            <Link href={providerHref(report, upstream, step)} className="link whitespace-nowrap">
              See the requests
            </Link>
          </p>
        );
      })}
      {!step && (
        <p className="text-sm text-muted-foreground">
          Point at a column to read that stretch of time, and press it to stay there.
        </p>
      )}
      {step && held && (
        <p className="text-sm text-muted-foreground">Press the column again, or Escape, to see the whole time.</p>
      )}
    </div>
  );
}

/**
 * How long a provider took for the first words, step by step: a dot at the
 * usual wait and a line up to the wait that one call in twenty exceeded. An
 * average would hide exactly those slow ones.
 */
export function WaitStrip({
  steps,
  highest,
  pick,
}: {
  steps: Step[];
  /** The top of the scale in milliseconds, the same for every provider so that they compare. */
  highest: number;
  pick: Pick;
}) {
  const [frame, width] = useWidth();
  const height = 44;
  const band = width / Math.max(1, steps.length);
  const y = (millis: number) => height - 2 - (Math.min(millis, highest) / highest) * (height - 6);
  return (
    <div ref={frame} className="relative min-w-0">
      <svg aria-hidden width={width} height={height} className="block overflow-visible">
        <line x1={0} x2={width} y1={y(0) + 0.5} y2={y(0) + 0.5} className="stroke-border" />
        <line x1={0} x2={width} y1={y(highest) + 0.5} y2={y(highest) + 0.5} className="stroke-border" />
        {width > 0 &&
          steps.map((step, index) => {
            const x = (index + 0.5) * band;
            return (
              <g key={step.start}>
                {(index === pick.at || index === pick.picked) && (
                  <rect x={index * band} y={0} width={band} height={height} className="fill-muted" />
                )}
                {step.firstByteP50Millis > 0 && (
                  <>
                    <line
                      x1={x}
                      x2={x}
                      y1={y(step.firstByteP50Millis)}
                      y2={y(step.firstByteP95Millis)}
                      className="stroke-input"
                      strokeWidth={Math.max(1, Math.min(3, band * 0.3))}
                    />
                    <circle
                      cx={x}
                      cy={y(step.firstByteP50Millis)}
                      r={Math.max(1.5, Math.min(3, band * 0.35))}
                      className="fill-foreground"
                    />
                  </>
                )}
              </g>
            );
          })}
      </svg>
      <span className="absolute top-0 right-0 -translate-y-1/2 bg-background pl-1 text-xs text-muted-foreground tabular-nums">
        {duration(highest)}
      </span>
    </div>
  );
}

const mostWays = 12;

/** Requests that needed a second try, drawn as a change of trains: where they started, where they arrived. */
export function Failovers({ report }: { report: HealthReport }) {
  const moved = report.failovers.filter(({ to }) => to !== "");
  const stranded = report.failovers.filter(({ to }) => to === "");
  const movedCount = moved.reduce((sum, entry) => sum + entry.requests, 0);
  const strandedCount = stranded.reduce((sum, entry) => sum + entry.requests, 0);
  if (report.failovers.length === 0) {
    return <p className="text-muted-foreground">Every request was answered by the first provider it was sent to.</p>;
  }
  // One row for each way a model took, whatever the kind of failure. The most common kind is named.
  const ways = new Map<string, Failover & { kinds: Map<FailureKind, number> }>();
  for (const entry of report.failovers) {
    const id = [entry.model, entry.from, entry.to].join("|");
    const way = ways.get(id) ?? { ...entry, requests: 0, lostMillis: 0, kinds: new Map() };
    way.requests += entry.requests;
    way.lostMillis += entry.lostMillis;
    way.kinds.set(entry.kind, (way.kinds.get(entry.kind) ?? 0) + entry.requests);
    way.kind = [...way.kinds.entries()].sort((left, right) => right[1] - left[1])[0][0];
    ways.set(id, way);
  }
  const sorted = [...ways.values()].sort(
    (left, right) => Number(left.to === "") - Number(right.to === "") || right.requests - left.requests,
  );
  return (
    <>
      <p className="mb-4 max-w-4xl text-pretty">
        <Figure>{count(movedCount)}</Figure> {movedCount === 1 ? "request was" : "requests were"} answered although the
        first call failed, so the person only waited longer.{" "}
        {strandedCount > 0 ? (
          <>
            <Figure>{count(strandedCount)}</Figure> found no provider that answered and failed.
          </>
        ) : (
          "None ran out of providers."
        )}
      </p>
      <ul className="border-t-2 border-foreground">
        {sorted.slice(0, mostWays).map((entry) => (
          <FailoverRow key={`${entry.model}-${entry.from}-${entry.to}`} entry={entry} report={report} />
        ))}
      </ul>
      {sorted.length > mostWays && (
        <p className="pt-3 text-muted-foreground">
          The {mostWays} most frequent of {sorted.length} ways.{" "}
          <Link href={searchHref(both("attempts > 1", during(report.from, report.to)), "all")} className="link">
            See every request that needed a second call
          </Link>
        </p>
      )}
    </>
  );
}

function FailoverRow({ entry, report }: { entry: Failover; report: HealthReport }) {
  const line = backgroundClass[modelLine(entry.model).slot];
  const filter = both(
    equals("model", entry.model),
    `${quote(entry.from)} in tried`,
    entry.to ? `attempts > 1 && !error && ${equals("upstream", entry.to)}` : "attempts > 1 && error",
    during(report.from, report.to),
  );
  const again = entry.to === entry.from;
  return (
    <li className="grid items-center gap-x-6 gap-y-1 border-b py-2.5 lg:grid-cols-[13rem_minmax(0,1.2fr)_minmax(0,1fr)_auto]">
      <ModelName model={entry.model} />
      {/* Two stops and the line between them, as on a map. A dashed line ends nowhere. */}
      <div className="flex items-center gap-2 font-semibold">
        <span className="whitespace-nowrap">{entry.from}</span>
        <span aria-hidden className="relative h-4 min-w-10 flex-1">
          <span
            className={cn(
              "absolute inset-x-2 top-[5px] h-1.5",
              entry.to ? line : "border-t-4 border-dashed border-input",
            )}
          />
          <span className="absolute top-0 left-0 size-4 rounded-full border-4 border-warning-fill bg-background" />
          <span
            className={cn(
              "absolute top-0 right-0 size-4 rounded-full border-4 bg-background",
              entry.to ? "border-foreground" : "border-critical-fill",
            )}
          />
        </span>
        <span className="sr-only">to</span>
        <span className={cn("whitespace-nowrap", !entry.to && "text-critical")}>
          {again ? "the same, again" : entry.to || "nowhere"}
        </span>
      </div>
      <p className="text-sm text-pretty text-muted-foreground">
        Mostly because {entry.from} {kindWords[entry.kind]}. It cost {duration(entry.lostMillis / entry.requests)} each.
      </p>
      <p className="text-sm whitespace-nowrap tabular-nums lg:text-right">
        <Link href={searchHref(filter, "all")} className="link">
          {count(entry.requests)} {entry.requests === 1 ? "request" : "requests"}
        </Link>
        {/* One of them, opened, tells the whole way it took. */}
        <Link href={`${searchHref(filter, "all")}&open=first`} className="link ml-3">
          {entry.requests === 1 ? "Open it" : "Open one"}
        </Link>
      </p>
    </li>
  );
}

/** One time a model was taken out at a provider: since when, why, and what the provider said last. */
export function BreakLine({ entry, now }: { entry: Break; now: number }) {
  const open = !entry.closedAt;
  const requestHref = entry.lastRequestId && searchHref(equals("request", entry.lastRequestId), "all");
  return (
    <div className="text-pretty">
      <p>
        <strong className="font-bold">{entry.model}</strong>{" "}
        {open ? (
          <>
            has been passed over since {timeOfDay(entry.openedAt)}.{" "}
            {Date.parse(entry.until) > now
              ? `The gateway tries here again in ${duration(Date.parse(entry.until) - now)}.`
              : "The gateway sends requests here again, and the first answer will show whether the provider is back."}
          </>
        ) : (
          <>
            was passed over from {moment(entry.openedAt, now)} to {timeOfDay(entry.closedAt ?? "")}, for{" "}
            {duration(Date.parse(entry.closedAt ?? "") - Date.parse(entry.openedAt))}.
          </>
        )}
      </p>
      <p className="text-muted-foreground">
        {entry.failures} {entry.failures === 1 ? "call" : "calls"} failed because the provider {kindWords[entry.kind]}.
        {entry.lastMessage && (
          <>
            {" "}
            It said last
            {entry.lastStatus ? ` with status ${entry.lastStatus}` : ""}:{" "}
            <q className="font-mono text-sm text-foreground">{entry.lastMessage}</q>
          </>
        )}{" "}
        {requestHref && (
          <Link href={`${requestHref}&open=first`} className="link whitespace-nowrap text-foreground">
            See such a request
          </Link>
        )}
      </p>
    </div>
  );
}
