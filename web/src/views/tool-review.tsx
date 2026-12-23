"use client";

import { Check, Eye, Pencil, Trash2, TriangleAlert } from "lucide-react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { type ReactNode, useState } from "react";
import { ActionDialog } from "@/components/action-dialog";
import { useMe } from "@/components/session-context";
import { Empty, ErrorNote, PageHeader, Result, Section } from "@/components/states";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Moment, UserName } from "@/components/values";
import { ApiError, mutate } from "@/lib/api/client";
import { useApi } from "@/lib/api/hooks";
import type {
  ReviewedTool,
  ToolApprovalResult,
  ToolDefinition,
  ToolReview,
  ToolRevocation,
  ToolServerList,
} from "@/lib/api/types.gen";
import {
  accessOf,
  accessWords,
  changes,
  describe,
  diffLines,
  diffWords,
  type Part,
  rest,
  reviewLead,
  rows,
  shown,
  toolsPath,
  waits,
} from "@/lib/tool-review";
import { useNow } from "@/lib/use-now";

export function ToolReviewView() {
  const key = useSearchParams().get("server");
  if (!key) {
    return (
      <Empty title="This link names no server">
        Open one from the <Link href="/tools">list of tools</Link>.
      </Empty>
    );
  }
  return <Review key={key} server={key} />;
}

/** What the last change did, as the gateway confirmed it. */
interface Outcome {
  approved: string[];
  removed: string[];
  revoked: string[];
  /** Tools the server changed again while the reviewer was reading. */
  moved: string[];
}

const nothing: Outcome = { approved: [], removed: [], revoked: [], moved: [] };

function Review({ server }: { server: string }) {
  const now = useNow();
  const { isAdmin } = useMe();
  const servers = useApi<ToolServerList>("/api/v1/mcp/servers");
  const review = useApi<ToolReview>(toolsPath(server));
  const [outcome, setOutcome] = useState<Outcome>();
  const [error, setError] = useState<ApiError>();
  const [asking, setAsking] = useState(false);
  const entry = servers.data?.items.find(({ key }) => key === server);
  const title = entry?.title ?? server;

  const failed = (cause: unknown) =>
    setError(cause instanceof ApiError ? cause : new ApiError(0, "The change failed.", ["Try again."]));

  const ask = async () => {
    setAsking(true);
    setError(undefined);
    setOutcome(undefined);
    try {
      await mutate<ToolReview>("POST", `${toolsPath(server)}/check`);
      review.reload();
    } catch (cause) {
      failed(cause);
    } finally {
      setAsking(false);
    }
  };

  const approve = async (tools: ReviewedTool[]) => {
    setError(undefined);
    const result = await mutate<ToolApprovalResult>("POST", `${toolsPath(server)}/approvals`, {
      tools: tools.map(({ name, offered }) => ({ name, hash: offered?.hash ?? "" })),
    });
    const dropped = new Set(tools.filter(({ offered }) => !offered).map(({ name }) => name));
    setOutcome({
      ...nothing,
      approved: result.approved.filter((name) => !dropped.has(name)),
      removed: result.approved.filter((name) => dropped.has(name)),
      moved: result.changed,
    });
    review.reload();
    servers.reload();
  };

  const revoke = async (tool: ReviewedTool) => {
    setError(undefined);
    const { revoked } = await mutate<ToolRevocation>(
      "DELETE",
      `${toolsPath(server)}/${encodeURIComponent(tool.name)}/approval`,
    );
    setOutcome({ ...nothing, revoked: revoked ? [tool.name] : [] });
    review.reload();
    servers.reload();
  };

  return (
    <>
      <PageHeader
        back={{ href: "/tools", label: "Tools" }}
        title={`Tools of ${title}`}
        lead={review.data && reviewLead(review.data)}
        description="A model reads the description of a tool as an instruction. People get the tools approved here, word for word as they were approved, so a server that changes one later changes nothing until somebody has read it."
      >
        {isAdmin && (
          <Button variant="outline" disabled={asking} onClick={ask}>
            {asking ? `Asking ${title}` : "Ask the server now"}
          </Button>
        )}
      </PageHeader>
      {error && <ErrorNote error={error} />}
      {outcome && <OutcomeNote outcome={outcome} title={title} />}
      <Result from={review} rows={8}>
        {(found) => (
          <Body
            review={found}
            title={title}
            now={now}
            canChange={isAdmin}
            onApprove={(tools) => approve(tools).catch(failed)}
            approveAll={approve}
            revoke={revoke}
          />
        )}
      </Result>
    </>
  );
}

function names(list: string[]): ReactNode {
  return list.map((name, index) => (
    <span key={name}>
      {index > 0 && ", "}
      <span className="font-mono text-[0.9375em]">{name}</span>
    </span>
  ));
}

/** Says what the gateway did, and what it did not do. It stays until the next change. */
function OutcomeNote({ outcome, title }: { outcome: Outcome; title: string }) {
  const { approved, removed, revoked, moved } = outcome;
  const done = approved.length + removed.length + revoked.length > 0;
  return (
    <div role="status" className="grid max-w-3xl gap-3">
      {done && (
        <div className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 rounded-sm bg-good-wash p-4">
          <Check aria-hidden className="mt-0.5 size-5 text-good" />
          <div>
            {approved.length > 0 && <p className="font-bold">Approved {names(approved)}</p>}
            {removed.length > 0 && <p className="font-bold">Took {names(removed)} out of people's list</p>}
            {revoked.length > 0 && <p className="font-bold">Revoked {names(revoked)}</p>}
            <p>
              Every replica of the gateway has the new list within seconds. A coding agent sees it when it next asks for
              its tools, which is a minute at most for a session that is open.
              {revoked.length > 0 && " New calls are refused from now on. A call that is already running finishes."}
            </p>
          </div>
        </div>
      )}
      {moved.length > 0 && (
        <div className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 rounded-sm bg-warning-wash p-4">
          <TriangleAlert aria-hidden className="mt-0.5 size-5 text-warning" />
          <div>
            <p className="font-bold">Not approved: {names(moved)}</p>
            <p>
              {title} changed {moved.length === 1 ? "this tool" : "these tools"} while you were reading, so the approval
              named a version that is no longer offered. Nothing happened to {moved.length === 1 ? "it" : "them"}. Read
              what the server offers now, below.
            </p>
          </div>
        </div>
      )}
      {!done && moved.length === 0 && (
        <p className="rounded-sm bg-muted p-4">Nothing changed: the tool had no approval any more.</p>
      )}
    </div>
  );
}

interface BodyProps {
  review: ToolReview;
  title: string;
  now: number;
  canChange: boolean;
  onApprove: (tools: ReviewedTool[]) => Promise<void>;
  approveAll: (tools: ReviewedTool[]) => Promise<void>;
  revoke: (tool: ReviewedTool) => Promise<void>;
}

function Body({ review, title, now, canChange, onApprove, approveAll, revoke }: BodyProps) {
  const waiting = review.tools.filter(waits);
  const fresh = waiting.filter(({ state }) => state === "new");
  const approved = review.tools.filter(({ state }) => state === "approved");
  const revoked = review.tools.filter(({ state }) => state === "revoked");

  return (
    <>
      <Looked review={review} title={title} now={now} />
      {review.tools.length === 0 && review.checkedAt && !review.problem && (
        <Empty title={`${title} lists no tools`}>
          The server answered, and has nothing to offer the account the gateway asked with.
        </Empty>
      )}
      {waiting.length > 0 && (
        <Section
          title="Waiting for a decision"
          description={
            canChange
              ? "Read each one as the model will. Approve what you would let a colleague's agent do on its own."
              : "Only an admin can approve these."
          }
          aside={
            canChange &&
            fresh.length > 1 && (
              <ActionDialog
                trigger={`Approve all ${fresh.length} new tools`}
                title={`Approve ${fresh.length} new tools of ${title}`}
                action={`Approve ${fresh.length} tools`}
                run={() => approveAll(fresh)}
                onDone={() => {}}
              >
                <p>Everyone who may use {title} gets these tools, as the server offers them now:</p>
                <ul className="max-h-60 overflow-y-auto font-mono text-sm">
                  {fresh.map((tool) => (
                    <li key={tool.name} className="flex justify-between gap-4 border-b py-1">
                      <span className="truncate">{tool.name}</span>
                      {tool.offered && (
                        <span className="shrink-0 font-sans">{accessWords[accessOf(tool.offered)]}</span>
                      )}
                    </li>
                  ))}
                </ul>
                <p>Tools that changed or that the server dropped are not part of this. Decide those one by one.</p>
              </ActionDialog>
            )
          }
        >
          <ul>
            {waiting.map((tool) => (
              <WaitingTool key={tool.name} tool={tool} now={now} canChange={canChange} onApprove={onApprove} />
            ))}
          </ul>
        </Section>
      )}
      {approved.length > 0 && (
        <Section
          title="Approved"
          description={`Everyone who may use ${title} gets ${approved.length === 1 ? "this tool" : `these ${approved.length} tools`} as the server offers ${approved.length === 1 ? "it" : "them"}. Rules of the kind GatewayTool can still keep one from a group, or refuse a call by its arguments.`}
        >
          <ul>
            {approved.map((tool) => (
              <SettledTool key={tool.name} tool={tool} now={now}>
                {canChange && (
                  <ActionDialog
                    trigger="Revoke"
                    title={`Revoke ${tool.name}`}
                    action={`Revoke ${tool.name}`}
                    danger
                    run={() => revoke(tool)}
                    onDone={() => {}}
                  >
                    <p>
                      <span className="font-mono text-sm">{tool.name}</span> leaves everyone's list within seconds, and
                      new calls are refused in every session. A call that is already running finishes.
                    </p>
                    <p>The tool stays revoked until an admin approves it again.</p>
                  </ActionDialog>
                )}
              </SettledTool>
            ))}
          </ul>
        </Section>
      )}
      {revoked.length > 0 && (
        <Section title="Revoked" description="An admin took these away. Nobody is offered them, and calls are refused.">
          <ul>
            {revoked.map((tool) => (
              <SettledTool key={tool.name} tool={tool} now={now}>
                {canChange && tool.offered && (
                  <Act label="Approve again" busy="Approving" run={() => onApprove([tool])} />
                )}
              </SettledTool>
            ))}
          </ul>
        </Section>
      )}
      {review.skipped && review.skipped.length > 0 && (
        <Section
          title="Left out"
          description={`${title} lists these, and the gateway can't offer them to anyone. Only the people who run the server can fix that.`}
        >
          <ul className="max-w-3xl">
            {review.skipped.map(({ name, reason }) => (
              <li key={name} className="border-b py-2">
                <span className="font-mono text-sm font-bold">{name}</span>
                <p className="text-muted-foreground">
                  <Marked text={reason} />
                </p>
              </li>
            ))}
          </ul>
        </Section>
      )}
    </>
  );
}

/** A sentence of the gateway, with what it put between backticks set as code. */
function Marked({ text }: { text: string }) {
  let offset = 0;
  return text.split("`").map((piece, index) => {
    const id = `${index % 2}${offset}`;
    offset += piece.length + 1;
    return index % 2 ? (
      <code key={id} className="font-mono text-[0.9375em] text-foreground">
        {piece}
      </code>
    ) : (
      <span key={id}>{piece}</span>
    );
  });
}

/** When the gateway last asked, as whom, and whether the server answered. */
function Looked({ review, title, now }: { review: ToolReview; title: string; now: number }) {
  if (!review.checkedAt) {
    return (
      <Empty title={`The gateway hasn't asked ${title} for its tools yet`}>
        It asks every 15 minutes. If people sign in to {title} themselves, it asks with the sign-in of the admin who
        looks: connect your own account under <Link href="/tools">Tools</Link>, then ask the server.
      </Empty>
    );
  }
  if (review.problem) {
    return (
      <div
        role="status"
        className="grid max-w-3xl grid-cols-[auto_minmax(0,1fr)] gap-x-3 rounded-sm bg-warning-wash p-4"
      >
        <TriangleAlert aria-hidden className="mt-0.5 size-5 text-warning" />
        <div>
          <p className="font-bold">
            {title} didn't answer when the gateway asked <Moment time={review.checkedAt} now={now} />
          </p>
          <p>{review.problem}</p>
          <p>People keep what is approved. Below is what the server offered at the look before.</p>
        </div>
      </div>
    );
  }
  return (
    <p className="text-muted-foreground">
      The gateway asked {title} <Moment time={review.checkedAt} now={now} />
      {review.checkedBy && (
        <>
          {" "}
          with the sign-in of <UserName id={review.checkedBy} />
        </>
      )}
      , and asks again every 15 minutes.
    </p>
  );
}

function StateBadge({ tool }: { tool: ReviewedTool }) {
  switch (tool.state) {
    case "new":
      return <Badge variant="warning">New</Badge>;
    case "changed":
      return <Badge variant="critical">Changed by the server</Badge>;
    case "gone":
      return <Badge variant="warning">Dropped by the server</Badge>;
    default:
      return null;
  }
}

const accessIcons = { reads: Eye, writes: Pencil, deletes: Trash2 };
const accessTitles = {
  reads: "The server says this tool changes nothing",
  writes: "The server says this tool changes things, and only adds to them",
  deletes: "This tool can delete or overwrite, or its server doesn't say that it can't",
};

function AccessBadge({ definition, was }: { definition: ToolDefinition; was?: ToolDefinition }) {
  const access = accessOf(definition);
  const Icon = accessIcons[access];
  const before = was && accessOf(was) !== access ? accessOf(was) : undefined;
  return (
    <Badge variant={access === "deletes" ? "critical" : "quiet"} title={accessTitles[access]}>
      <Icon aria-hidden />
      {accessWords[access]}
      {before && <span className="font-normal text-muted-foreground">, was {accessWords[before].toLowerCase()}</span>}
    </Badge>
  );
}

/** A button that makes a change and waits for the gateway to confirm it. */
function Act({ label, busy, run }: { label: string; busy: string; run: () => Promise<void> }) {
  const [running, setRunning] = useState(false);
  return (
    <Button
      size="sm"
      disabled={running}
      onClick={async () => {
        setRunning(true);
        await run();
        setRunning(false);
      }}
    >
      {running ? busy : label}
    </Button>
  );
}

function Words({ parts }: { parts: Part[] }) {
  return (
    <p className="max-w-prose text-pretty whitespace-pre-wrap">
      {rows(parts).map(({ id, text, change }) => {
        if (change === "same") return <span key={id}>{text}</span>;
        return change === "added" ? (
          <ins key={id} className="rounded-xs bg-good-wash font-semibold text-good decoration-1 underline-offset-2">
            <span className="sr-only">Added: </span>
            {text}
          </ins>
        ) : (
          <del key={id} className="rounded-xs bg-critical-wash text-critical">
            <span className="sr-only">Removed: </span>
            {text}
          </del>
        );
      })}
    </p>
  );
}

const lineMarks = { same: " ", added: "+", removed: "-" };
const lineColors = { same: "", added: "bg-good-wash text-good", removed: "bg-critical-wash text-critical" };

function Lines({ parts }: { parts: Part[] }) {
  return (
    <pre className="max-h-96 max-w-3xl overflow-auto rounded-sm bg-muted py-2 font-mono text-[0.8125rem] leading-relaxed">
      {rows(parts, true).map(({ id, text, change }) => (
        <span key={id} className={`block px-3 ${lineColors[change]}`}>
          <span aria-hidden className="mr-2 select-none">
            {lineMarks[change]}
          </span>
          {change !== "same" && <span className="sr-only">{change === "added" ? "Added: " : "Removed: "}</span>}
          {text}
        </span>
      ))}
    </pre>
  );
}

/** The description and the rest of a definition, with what changed since the approval marked. */
function Definition({ tool }: { tool: ReviewedTool }) {
  const current = shown(tool);
  const compared = tool.state === "changed" ? tool.approved : undefined;
  const [text, before] = [describe(current), describe(compared)];
  const [other, otherBefore] = [rest(current), rest(compared)];
  const otherChanged = compared !== undefined && other !== otherBefore;
  return (
    <div className="mt-4 grid gap-4">
      <div>
        <h4 className="text-sm font-bold">Description, which the model reads as an instruction</h4>
        {text || before ? (
          <Words parts={compared ? diffWords(before, text) : [{ text, change: "same" }]} />
        ) : (
          <p className="text-muted-foreground">The tool has none.</p>
        )}
      </div>
      {(other || otherBefore) && (
        <details open={otherChanged}>
          <summary className="cursor-pointer text-sm font-bold">
            Parameters and annotations{otherChanged && ", changed"}
          </summary>
          <div className="mt-2">
            <Lines parts={compared ? diffLines(otherBefore, other) : [{ text: other, change: "same" }]} />
          </div>
        </details>
      )}
    </div>
  );
}

function Standing({ tool, now }: { tool: ReviewedTool; now: number }) {
  const approvedBy = tool.by && tool.at && (
    <>
      <UserName id={tool.by} /> approved <Moment time={tool.at} now={now} />
    </>
  );
  switch (tool.state) {
    case "changed": {
      const what = changes(tool);
      return (
        <>
          The server changed the {what.length ? what.join(" and ") : "definition"}
          {tool.offeredAt && (
            <>
              {" "}
              <Moment time={tool.offeredAt} now={now} />
            </>
          )}
          . People keep the version {approvedBy ?? "that was approved"} until you approve this one.
        </>
      );
    }
    case "gone":
      return (
        <>
          The server no longer lists this tool. People are still offered the version {approvedBy ?? "that was approved"}
          , and their calls fail at the server.
        </>
      );
    default:
      return (
        <>
          Nobody gets this tool until it is approved.
          {tool.offeredAt && (
            <>
              {" "}
              The server first listed it <Moment time={tool.offeredAt} now={now} />.
            </>
          )}
        </>
      );
  }
}

const approveLabels = { new: "Approve this tool", changed: "Approve this version", gone: "Take it out of the list" };

function WaitingTool({
  tool,
  now,
  canChange,
  onApprove,
}: {
  tool: ReviewedTool;
  now: number;
  canChange: boolean;
  onApprove: (tools: ReviewedTool[]) => Promise<void>;
}) {
  const current = shown(tool);
  const label = approveLabels[tool.state as keyof typeof approveLabels] ?? approveLabels.new;
  return (
    <li className="border-b py-6 first:pt-1">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <h3 className="font-mono text-lg leading-tight font-bold break-all">{tool.name}</h3>
        <StateBadge tool={tool} />
        {current && <AccessBadge definition={current} was={tool.state === "changed" ? tool.approved : undefined} />}
      </div>
      <p className="mt-1 max-w-prose text-pretty text-muted-foreground">
        <Standing tool={tool} now={now} />
      </p>
      {tool.warnings?.map((warning) => (
        <p
          key={warning}
          className="mt-3 grid max-w-3xl grid-cols-[auto_minmax(0,1fr)] gap-x-3 rounded-sm bg-warning-wash p-3"
        >
          <TriangleAlert aria-hidden className="mt-0.5 size-5 text-warning" />
          <span>
            <Marked text={warning} />
          </span>
        </p>
      ))}
      <Definition tool={tool} />
      {canChange && (
        <div className="mt-5 flex flex-wrap items-center gap-x-4 gap-y-2">
          <Act
            label={label}
            busy={tool.state === "gone" ? "Taking it out" : "Approving"}
            run={() => onApprove([tool])}
          />
          {tool.offered && (
            <span className="text-sm text-muted-foreground" title="The approval names this version, and no other">
              Version <span className="font-mono">{tool.offered.hash.slice(0, 12)}</span>
            </span>
          )}
        </div>
      )}
    </li>
  );
}

/** A tool nobody has to decide about: its name, what it does, and who decided last. */
function SettledTool({ tool, now, children }: { tool: ReviewedTool; now: number; children?: ReactNode }) {
  const current = shown(tool);
  return (
    <li className="grid gap-x-8 gap-y-2 border-b py-3 md:grid-cols-[minmax(0,1fr)_auto] md:items-start">
      <details className="min-w-0">
        <summary className="cursor-pointer list-none [&::-webkit-details-marker]:hidden">
          <span className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
            <span className="font-mono font-bold break-all underline decoration-dotted underline-offset-4">
              {tool.name}
            </span>
            {current && <AccessBadge definition={current} />}
          </span>
          <span className="mt-0.5 line-clamp-2 block max-w-prose text-muted-foreground">
            {describe(current) || "No description."}
          </span>
        </summary>
        <Definition tool={{ ...tool, state: "approved" }} />
      </details>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 md:justify-end">
        {tool.by && tool.at && (
          <span className="text-sm text-muted-foreground">
            <UserName id={tool.by} />, <Moment time={tool.at} now={now} />
          </span>
        )}
        {children}
      </div>
    </li>
  );
}
