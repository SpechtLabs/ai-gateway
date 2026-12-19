"use client";

import { useState } from "react";
import { Segmented } from "@/components/segmented";
import { SpendChart } from "@/components/spend-chart";
import { Section } from "@/components/states";
import { Button } from "@/components/ui/button";
import type { UsageSummary } from "@/lib/api/types.gen";
import { money } from "@/lib/format";
import { ranges } from "@/lib/url-state";
import { daysBetween } from "@/lib/usage";

export function RangePicker({ value, onChange }: { value: string; onChange: (value: string) => void }) {
  return <Segmented label="Time range" value={value} options={ranges} onChange={onChange} />;
}

/** Spend per day, as a chart or as the same numbers in a table. */
export function SpendOverTime({ summary }: { summary: UsageSummary }) {
  const [asTable, setAsTable] = useState(false);
  const total = summary.items.reduce((sum, row) => sum + row.costMicros, 0);
  return (
    <Section
      title={`${money(total)} spent`}
      aside={
        <Button variant="ghost" onClick={() => setAsTable(!asTable)}>
          {asTable ? "Show the chart" : "Show as a table"}
        </Button>
      }
    >
      <SpendChart rows={summary.items} days={daysBetween(summary.from, summary.to)} asTable={asTable} />
    </Section>
  );
}
