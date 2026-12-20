"use client";

import { type ReactNode, useState } from "react";
import { Segmented } from "@/components/segmented";
import { SpendChart } from "@/components/spend-chart";
import { Section } from "@/components/states";
import { Button } from "@/components/ui/button";
import type { UsageSummary } from "@/lib/api/types.gen";
import { ranges } from "@/lib/url-state";
import { daysBetween } from "@/lib/usage";

export function RangePicker({ value, onChange }: { value: string; onChange: (value: string) => void }) {
  return <Segmented label="Time range" value={value} options={ranges} onChange={onChange} />;
}

/** Spend per day, as a chart or as the same numbers in a table. `children` is the sentence above it. */
export function SpendOverTime({
  title,
  summary,
  children,
}: {
  title: string;
  summary: UsageSummary;
  children?: ReactNode;
}) {
  const [asTable, setAsTable] = useState(false);
  return (
    <Section
      title={title}
      aside={
        <Button variant="outline" size="sm" onClick={() => setAsTable(!asTable)}>
          {asTable ? "Show the chart" : "Show as a table"}
        </Button>
      }
    >
      {children}
      <div className="mt-6">
        <SpendChart rows={summary.items} days={daysBetween(summary.from, summary.to)} asTable={asTable} />
      </div>
    </Section>
  );
}
