"use client";

import Link from "next/link";
import { ActionDialog, Field } from "@/components/action-dialog";
import { useMe } from "@/components/session-context";
import { Empty, PageHeader, Result } from "@/components/states";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Table, TableCell, TableHead, TableRow } from "@/components/ui/table";
import { Moment, ShortId } from "@/components/values";
import { mutate } from "@/lib/api/client";
import { useApi } from "@/lib/api/hooks";
import type { ShadowReport, ShadowReportList } from "@/lib/api/types.gen";
import { count, duration } from "@/lib/format";
import { searchHref } from "@/lib/navigation";
import { quote } from "@/lib/query/grammar";
import { useNow } from "@/lib/use-now";

const refresh = 15_000;

/** Runs with this tag compare policies, and the sample has no effect on them. */
const policiesTag = "policies";

export function ShadowView() {
  const now = useNow(refresh);
  const { isAdmin } = useMe();
  const reports = useApi<ShadowReportList>("/api/v1/shadow/reports", refresh);
  return (
    <>
      <PageHeader title="Shadow runs">
        <span className="text-ink-soft">What a candidate would have done differently</span>
        {isAdmin && (
          <div className="ml-auto">
            <StartDialog onDone={reports.reload} />
          </div>
        )}
      </PageHeader>
      <Result from={reports} rows={6}>
        {({ items }) =>
          items.length ? (
            <ul className="divide-y divide-line border-y border-line">
              {items.map((report) => (
                <Report key={report.run.id} report={report} now={now} onChange={reports.reload} />
              ))}
            </ul>
          ) : (
            <Empty title="No shadow runs yet">
              Deploy a candidate with a tag and without traffic, then start a run to compare it with the live gateway.
            </Empty>
          )
        }
      </Result>
    </>
  );
}

function Report({ report, now, onChange }: { report: ShadowReport; now: number; onChange: () => void }) {
  const { run } = report;
  const { isAdmin } = useMe();
  const running = Date.parse(run.endsAt) > now;
  const different = report.compared - report.identical;
  const numbers = [
    ["compared", report.compared],
    ["identical", report.identical],
    ["different", different],
    ["dropped", report.dropped],
    ["failed", report.failed],
  ] as const;

  return (
    <li className="py-4">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <h2 className="font-semibold">{run.tag}</h2>
        <span className="text-ink-soft">
          {run.mode}, {run.tag === policiesTag ? "every request" : `${run.samplePercent}% of requests`}, started{" "}
          <Moment time={run.startedAt} now={now} /> by <ShortId id={run.startedBy} />
        </span>
        {running ? (
          <Badge>Running, ends in {duration(Date.parse(run.endsAt) - now)}</Badge>
        ) : (
          <span className="text-ink-soft">ran for {duration(Date.parse(run.endsAt) - Date.parse(run.startedAt))}</span>
        )}
        {running && isAdmin && (
          <div className="ml-auto">
            <ActionDialog
              trigger="Stop"
              title={`Stop the run of ${run.tag}`}
              action="Stop the run"
              danger
              run={() => mutate("DELETE", `/api/v1/shadow/runs/${encodeURIComponent(run.id)}`)}
              onDone={onChange}
            >
              <p>The gateway stops sending copies. What was compared so far stays here.</p>
            </ActionDialog>
          </div>
        )}
      </div>

      <dl className="my-2 flex flex-wrap gap-x-6 tabular-nums">
        {numbers.map(([name, value]) => (
          <div key={name} className="flex gap-1.5">
            <dd className={value ? "font-semibold" : "text-ink-soft"}>{count(value)}</dd>
            <dt className="text-ink-soft">{name}</dt>
          </div>
        ))}
      </dl>

      {report.differences.length > 0 ? (
        <Table>
          <thead>
            <tr>
              <TableHead>Type</TableHead>
              <TableHead>Difference</TableHead>
              <TableHead numeric>Count</TableHead>
              <TableHead>Examples</TableHead>
            </tr>
          </thead>
          <tbody>
            {report.differences.map((difference) => (
              <TableRow key={`${difference.type} ${difference.summary}`}>
                <TableCell>{difference.type}</TableCell>
                <TableCell>{difference.summary}</TableCell>
                <TableCell numeric>{count(difference.count)}</TableCell>
                <TableCell>
                  <span className="flex flex-wrap gap-x-3">
                    {difference.examples.map((example) => (
                      <Link key={example} href={searchHref(quote(example), "all")} className="underline">
                        <ShortId id={example} />
                      </Link>
                    ))}
                  </span>
                </TableCell>
              </TableRow>
            ))}
          </tbody>
        </Table>
      ) : (
        <p className="text-ink-soft">{report.compared ? "No differences." : "Nothing compared yet."}</p>
      )}
    </li>
  );
}

function StartDialog({ onDone }: { onDone: () => void }) {
  return (
    <ActionDialog
      trigger="Start a run"
      title="Start a shadow run"
      action="Start the run"
      run={(form) =>
        mutate("POST", "/api/v1/shadow/runs", {
          tag: String(form.get("tag")).trim(),
          samplePercent: Number(form.get("sample")),
          durationSeconds: Number(form.get("minutes")) * 60,
        })
      }
      onDone={onDone}
    >
      <p>
        The candidate gets copies of requests and the live answers. It doesn't call providers. To compare policies
        instead, run <code className="font-mono">aigw shadow start --policies</code>.
      </p>
      <Field label="Tag of the candidate" hint="The tag its revision was deployed with.">
        <Input name="tag" required autoComplete="off" defaultValue="candidate" />
      </Field>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Percent of requests">
          <Input name="sample" type="number" min="0.1" max="100" step="0.1" required defaultValue="10" />
        </Field>
        <Field label="Minutes">
          <Input name="minutes" type="number" min="1" max="1440" required defaultValue="60" />
        </Field>
      </div>
    </ActionDialog>
  );
}
