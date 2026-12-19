"use client";

import { FlaskConical } from "lucide-react";
import Link from "next/link";
import { ActionDialog, Field } from "@/components/action-dialog";
import { useMe } from "@/components/session-context";
import { Empty, PageHeader, Result } from "@/components/states";
import { Badge } from "@/components/ui/badge";
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Moment, ShortId } from "@/components/values";
import { mutate } from "@/lib/api/client";
import { useApi } from "@/lib/api/hooks";
import type { ShadowReport, ShadowReportList } from "@/lib/api/types.gen";
import { equals } from "@/lib/filter/language";
import { count, duration } from "@/lib/format";
import { searchHref } from "@/lib/navigation";
import { useNow } from "@/lib/use-now";
import { cn } from "@/lib/utils";

const refresh = 15_000;

/** Runs with this tag compare policies, and the sample has no effect on them. */
const policiesTag = "policies";

export function ShadowView() {
  const now = useNow(refresh);
  const { isAdmin } = useMe();
  const reports = useApi<ShadowReportList>("/api/v1/shadow/reports", refresh);
  return (
    <>
      <PageHeader title="Shadow runs" description="What a candidate would have done differently from the live gateway.">
        {isAdmin && <StartDialog onDone={reports.reload} />}
      </PageHeader>
      <Result from={reports} rows={6}>
        {({ items }) =>
          items.length ? (
            <ul className="grid gap-4">
              {items.map((report) => (
                <Report key={report.run.id} report={report} now={now} onChange={reports.reload} />
              ))}
            </ul>
          ) : (
            <Empty icon={FlaskConical} title="No shadow runs yet">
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
    <li>
      <Card>
        <CardHeader className="border-b">
          <CardTitle className="flex flex-wrap items-center gap-2">
            <h2>{run.tag}</h2>
            {running ? (
              <Badge variant="good">Running, ends in {duration(Date.parse(run.endsAt) - now)}</Badge>
            ) : (
              <Badge variant="secondary">Ran for {duration(Date.parse(run.endsAt) - Date.parse(run.startedAt))}</Badge>
            )}
          </CardTitle>
          <CardDescription>
            {run.mode}, {run.tag === policiesTag ? "every request" : `${run.samplePercent}% of requests`}, started{" "}
            <Moment time={run.startedAt} now={now} /> by <ShortId id={run.startedBy} />
          </CardDescription>
          {running && isAdmin && (
            <CardAction>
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
            </CardAction>
          )}
        </CardHeader>
        <CardContent className="-mb-4 px-0">
          <dl className="grid grid-cols-2 gap-y-3 px-4 pb-4 tabular-nums sm:grid-cols-5">
            {numbers.map(([name, value]) => (
              <div key={name} className="flex flex-col-reverse">
                <dd className={cn("text-xl font-semibold", !value && "text-muted-foreground")}>{count(value)}</dd>
                <dt className="text-xs text-muted-foreground capitalize">{name}</dt>
              </div>
            ))}
          </dl>

          {report.differences.length > 0 ? (
            <Table className="border-t">
              <TableHeader>
                <TableRow className="hover:bg-transparent">
                  <TableHead>Type</TableHead>
                  <TableHead>Difference</TableHead>
                  <TableHead numeric>Count</TableHead>
                  <TableHead>Examples</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {report.differences.map((difference) => (
                  <TableRow key={`${difference.type} ${difference.summary}`}>
                    <TableCell>{difference.type}</TableCell>
                    <TableCell>{difference.summary}</TableCell>
                    <TableCell numeric>{count(difference.count)}</TableCell>
                    <TableCell>
                      <span className="flex flex-wrap gap-x-3">
                        {difference.examples.map((example) => (
                          <Link
                            key={example}
                            href={searchHref(equals("request", example), "all")}
                            className="underline"
                          >
                            <ShortId id={example} />
                          </Link>
                        ))}
                      </span>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          ) : (
            <p className="border-t px-4 py-3 text-muted-foreground">
              {report.compared ? "No differences." : "Nothing compared yet."}
            </p>
          )}
        </CardContent>
      </Card>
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
