"use client";

import Link from "next/link";
import { ActionDialog, Field } from "@/components/action-dialog";
import { useMe } from "@/components/session-context";
import { Empty, Figure, PageHeader, Result, Section } from "@/components/states";
import { Badge } from "@/components/ui/badge";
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

const refresh = 15_000;

/** Runs with this tag compare policies, and the sample has no effect on them. */
const policiesTag = "policies";

export function ShadowView() {
  const now = useNow(refresh);
  const { isAdmin } = useMe();
  const reports = useApi<ShadowReportList>("/api/v1/shadow/reports", refresh);
  return (
    <>
      <PageHeader
        title="Shadow runs"
        description="A shadow run sends copies of real requests to a new version of the gateway that serves nobody yet, and lists what it would have done differently."
      >
        {isAdmin && <StartDialog onDone={reports.reload} />}
      </PageHeader>
      <Result from={reports} rows={6}>
        {({ items }) =>
          items.length ? (
            <ul className="flex flex-col gap-10">
              {items.map((report) => (
                <Report key={report.run.id} report={report} now={now} onChange={reports.reload} />
              ))}
            </ul>
          ) : (
            <Empty title="No shadow runs yet">
              Deploy the new version with a tag and without traffic, then start a run to compare it with the live
              gateway.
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
  return (
    <li>
      <Section
        title={run.tag}
        description={
          <>
            {running ? (
              <Badge variant="good">Running, ends in {duration(Date.parse(run.endsAt) - now)}</Badge>
            ) : (
              `Ran for ${duration(Date.parse(run.endsAt) - Date.parse(run.startedAt))}`
            )}
            , on {run.tag === policiesTag ? "every request" : `${run.samplePercent}% of requests`}. Started{" "}
            <Moment time={run.startedAt} now={now} /> by <ShortId id={run.startedBy} />.
          </>
        }
        aside={
          running &&
          isAdmin && (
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
          )
        }
      >
        <p className="max-w-4xl text-lg leading-snug text-pretty">
          {report.compared === 0 ? (
            running ? (
              "Nothing was compared yet."
            ) : (
              "Nothing was compared: no request came in while it ran."
            )
          ) : (
            <>
              Of <Figure>{count(report.compared)}</Figure> compared requests, <Figure>{count(report.identical)}</Figure>{" "}
              came out the same and <Figure>{count(different)}</Figure> differently.
            </>
          )}
          {report.dropped > 0 && ` ${count(report.dropped)} copies were left out because the new version was slow.`}
          {report.failed > 0 && ` It didn't answer ${count(report.failed)}.`}
        </p>

        {report.differences.length > 0 && (
          <div className="mt-5">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>About</TableHead>
                  <TableHead>What differed</TableHead>
                  <TableHead numeric>How often</TableHead>
                  <TableHead>Examples</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {report.differences.map((difference) => (
                  <TableRow key={`${difference.type} ${difference.summary}`}>
                    <TableCell>{difference.type}</TableCell>
                    <TableCell className="font-semibold">{difference.summary}</TableCell>
                    <TableCell numeric>{count(difference.count)}</TableCell>
                    <TableCell>
                      <span className="flex flex-wrap gap-x-3">
                        {difference.examples.map((example) => (
                          <Link key={example} href={searchHref(equals("request", example), "all")} className="link">
                            <ShortId id={example} />
                          </Link>
                        ))}
                      </span>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </Section>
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
        The new version gets copies of requests and of the live answers. It calls no provider, so a run costs nothing.
        To compare policies instead, run <code className="font-mono text-sm">aigw shadow start --policies</code>.
      </p>
      <Field label="Tag of the new version" hint="The tag it was deployed with.">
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
