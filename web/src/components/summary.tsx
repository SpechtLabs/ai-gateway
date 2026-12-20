import type { ReactNode } from "react";
import { Figure } from "@/components/states";
import type { UsageSummaryRow } from "@/lib/api/types.gen";
import { count, money, percent } from "@/lib/format";

function add(rows: UsageSummaryRow[]) {
  let requests = 0;
  let errors = 0;
  let costMicros = 0;
  for (const row of rows) {
    requests += row.requests;
    errors += row.errors;
    costMicros += row.costMicros;
  }
  return { requests, errors, costMicros };
}

/** "twice as much as", "12% less than", for a time against the time before it. */
export function compared(current: number, earlier: number): string {
  const ratio = current / earlier;
  if (ratio >= 10) return "many times what it was";
  if (ratio >= 1.95) return `${Number(ratio.toFixed(1))} times as much as`;
  if (ratio >= 1.05) return `${percent(ratio - 1)} more than`;
  if (ratio > 0.95) return "about as much as";
  return `${percent(1 - ratio)} less than`;
}

/**
 * What a time cost, as a sentence: who spent how much on how many requests,
 * how that compares with the time before, and how many requests failed.
 */
export function SpendSentence({
  rows,
  before,
  days,
  who = "you",
  people,
}: {
  rows: UsageSummaryRow[];
  /** The rows of the same length of time before. Without them nothing is compared. */
  before?: UsageSummaryRow[];
  days: number;
  /** Whose spending it is, as the subject of the sentence. */
  who?: string;
  /** How many people the rows are about, when that is more than one. */
  people?: number;
}) {
  const now = add(rows);
  const then = before && add(before);
  const span = days === 1 ? "Today" : `In the last ${days} days`;
  const earlier = days === 1 ? "yesterday" : `in the ${days} days before`;
  const subject: ReactNode = people ? (
    <>
      <Figure>{count(people)}</Figure> {people === 1 ? "person" : "people"}
    </>
  ) : (
    who
  );
  const each = people && people > 1 ? `, ${money(now.costMicros / people)} each on average` : "";
  const comparison =
    then && then.costMicros > 0 && now.costMicros > 0
      ? `That is ${compared(now.costMicros, then.costMicros)} ${earlier}.`
      : "";

  return (
    <p className="max-w-4xl text-lg leading-snug text-pretty">
      {span} {subject} spent <Figure>{money(now.costMicros)}</Figure> on <Figure>{count(now.requests)}</Figure>{" "}
      {now.requests === 1 ? "request" : "requests"}
      {each}. {comparison}{" "}
      {now.errors > 0 ? (
        <>
          <Figure>{count(now.errors)}</Figure> {now.errors === 1 ? "request" : "requests"} failed, which is{" "}
          {percent(now.errors / now.requests)}.
        </>
      ) : (
        now.requests > 0 && "None failed."
      )}
    </p>
  );
}
