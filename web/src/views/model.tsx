"use client";

import { ArrowRight, CalendarClock, Globe, Lock } from "lucide-react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { type ReactNode, useState } from "react";
import { Code, CopyButton } from "@/components/copy";
import { ModelStatus } from "@/components/model-status";
import { RouteRail } from "@/components/route-rail";
import { Empty, ErrorNote, Loading, Result, Section } from "@/components/states";
import { Stat } from "@/components/stats";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { ModelSwatch } from "@/components/values";
import { withParams } from "@/lib/api/client";
import { useApi } from "@/lib/api/hooks";
import type { AutoModel, Discovery, Model, ModelList, ModelPrice, UsageSummary } from "@/lib/api/types.gen";
import { both, equals, since } from "@/lib/filter/language";
import { compact, count, dayLabel, duration, money, percent } from "@/lib/format";
import { formatNames, rate, requestCost } from "@/lib/models";
import { modelHref, searchHref } from "@/lib/navigation";
import { claudeCode, codex, curl, gatewayOf, python } from "@/lib/snippets";
import { rangeOf } from "@/lib/url-state";
import { useNow } from "@/lib/use-now";

const refresh = 30_000;

export function ModelView() {
  const name = useSearchParams().get("name");
  const now = useNow();
  const models = useApi<ModelList>("/api/v1/models?all=true", refresh);

  if (!name) {
    return (
      <Empty title="The link names no model">
        Open one from the <Link href="/models">list of models</Link>.
      </Empty>
    );
  }
  if (models.error && !models.data) return <ErrorNote error={models.error} retry={models.reload} />;
  if (!models.data) return <Loading rows={8} />;

  const model = models.data.items.find((item) => item.name === name || item.aliases?.includes(name));
  if (!model) {
    return (
      <Empty title={`There is no model called ${name}`}>
        It may have been retired, or it belongs to a group you aren't in. See the{" "}
        <Link href="/models">list of models</Link>.
      </Empty>
    );
  }
  return <Details model={model} all={models.data.items} now={now} />;
}

function Details({ model, all, now }: { model: Model; all: Model[]; now: number }) {
  return (
    <>
      <header className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
        <div className="min-w-0">
          <p className="text-muted-foreground">{model.auto ? "Router" : model.vendor || "Model"}</p>
          <h1 className="flex items-center text-2xl font-semibold tracking-tight">
            <ModelSwatch model={model.name} />
            {model.displayName || model.name}
          </h1>
          <p className="mt-1 flex flex-wrap items-center gap-x-1 text-muted-foreground">
            <code className="font-mono text-foreground">{model.name}</code>
            <CopyButton text={model.name} what="the model ID" />
            {model.aliases?.length ? <span>also answers to {model.aliases.join(", ")}</span> : null}
          </p>
          {model.description && <p className="mt-2 max-w-prose">{model.description}</p>}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {model.webSearch && (
            <Badge variant="outline">
              <Globe aria-hidden />
              Web search
            </Badge>
          )}
          {model.retires && (
            <Badge variant="warning" title="After this day the model answers no more requests">
              <CalendarClock aria-hidden />
              Retires {dayLabel(model.retires)}
            </Badge>
          )}
          <ModelStatus model={model} now={now} />
        </div>
      </header>

      {!model.allowed && <Locked model={model} />}

      {model.auto ? (
        <Section
          title="How it picks"
          description="The first request of a conversation decides. Later requests stay with that model, so that its cache keeps working."
        >
          <AutoRules auto={model.auto} all={all} />
        </Section>
      ) : (
        <Section
          title="Where it runs"
          description={
            (model.route?.length ?? 0) > 1
              ? "Requests go to the first provider. When it fails or its quota is full, the gateway moves on without you noticing."
              : "One provider serves this model, so there is no failover."
          }
        >
          <RouteRail route={model.route ?? []} now={now} />
        </Section>
      )}

      {!model.auto && (
        <div className="grid gap-6 xl:grid-cols-2">
          <Section title="Limits and formats">
            <dl className="grid grid-cols-[9rem_minmax(0,1fr)] gap-x-4 gap-y-2">
              <Row name="Context window">
                {model.contextWindow ? `${count(model.contextWindow)} tokens` : "Not stated"}
              </Row>
              <Row name="Longest answer">{model.maxOutput ? `${count(model.maxOutput)} tokens` : "Not stated"}</Row>
              <Row name="Formats">
                <ul className="space-y-1">
                  {(model.formats ?? []).map((format, index) => (
                    <li key={format}>
                      <code className="font-mono">{formatNames[format]?.path ?? format}</code>{" "}
                      <span className="text-muted-foreground">
                        {index === 0 ? "native" : "translated by the gateway"}
                      </span>
                    </li>
                  ))}
                </ul>
              </Row>
              <Row name="Web search">{model.webSearch ? "Yes, through the provider or the gateway" : "No"}</Row>
              <Row name="Open to">
                {model.everyone
                  ? "Everyone who can sign in"
                  : model.grantedTo?.length
                    ? `The groups ${model.grantedTo.join(", ")}`
                    : "Nobody yet"}
              </Row>
            </dl>
          </Section>
          {model.price ? (
            <Section title="Price" description="US dollars per million tokens, as your budget counts them.">
              <Price price={model.price} />
            </Section>
          ) : (
            <Section title="Price">
              <p className="text-muted-foreground">
                No price is configured, so requests to it cost your budget nothing.
              </p>
            </Section>
          )}
        </div>
      )}

      <YourUsage model={model} now={now} />
      {model.allowed && <UseIt model={model} />}
    </>
  );
}

function Row({ name, children }: { name: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{name}</dt>
      <dd className="min-w-0">{children}</dd>
    </>
  );
}

function Locked({ model }: { model: Model }) {
  return (
    <Alert>
      <Lock aria-hidden />
      <AlertTitle>You can't use this model yet</AlertTitle>
      <AlertDescription>
        {model.grantedTo?.length ? (
          <>
            It is open to {model.grantedTo.length === 1 ? "the group" : "the groups"}{" "}
            <strong className="font-medium text-foreground">{model.grantedTo.join(", ")}</strong>. Ask whoever manages
            groups at your identity provider to add you to one, then sign in again.
          </>
        ) : (
          "No group may use it at the moment. Ask an operator of the gateway."
        )}
      </AlertDescription>
    </Alert>
  );
}

function AutoRules({ auto, all }: { auto: AutoModel; all: Model[] }) {
  const label = (name: string) => all.find((item) => item.name === name)?.displayName || name;
  const rules = auto.rules ?? [];
  return (
    <ol className="space-y-2">
      {rules.map((rule) => {
        const when = [
          rule.maxPromptBytes !== undefined && `the prompt is shorter than ${compact(rule.maxPromptBytes)} bytes`,
          rule.tools === true && "it brings tools",
          rule.tools === false && "it brings no tools",
          rule.effort?.length && `the effort is ${rule.effort.join(" or ")}`,
        ].filter(Boolean);
        return (
          <li key={JSON.stringify(rule)} className="flex flex-wrap items-center gap-x-2 gap-y-1 rounded-lg border p-3">
            <span className="text-muted-foreground">When {when.join(" and ") || "anything is asked"}</span>
            <ArrowRight aria-hidden className="size-4 text-muted-foreground" />
            <Link href={modelHref(rule.model)} className="font-medium underline-offset-4 hover:underline">
              {label(rule.model)}
            </Link>
          </li>
        );
      })}
      <li className="flex flex-wrap items-center gap-x-2 gap-y-1 rounded-lg border p-3">
        <span className="text-muted-foreground">{rules.length ? "Otherwise" : "Always"}</span>
        <ArrowRight aria-hidden className="size-4 text-muted-foreground" />
        <Link href={modelHref(auto.default)} className="font-medium underline-offset-4 hover:underline">
          {label(auto.default)}
        </Link>
      </li>
    </ol>
  );
}

function Price({ price }: { price: ModelPrice }) {
  const [input, setInput] = useState("20000");
  const [output, setOutput] = useState("1500");
  if (price.free) return <p>Requests to this model are free. They don't count against any budget.</p>;
  const tokens = (text: string) => Math.max(0, Number.parseInt(text.replace(/\D/g, ""), 10) || 0);
  const cost = requestCost(price, tokens(input), tokens(output));
  const rows = [
    { label: "Standard", rates: price },
    ...(price.tiers ?? []).map((tier) => ({
      label: `Prompts over ${compact(tier.aboveInputTokens)} tokens`,
      rates: tier,
    })),
  ];
  return (
    <div className="space-y-4">
      <Table>
        <TableHeader>
          <TableRow className="hover:bg-transparent">
            <TableHead className="pl-0">Rate</TableHead>
            <TableHead numeric>Input</TableHead>
            <TableHead numeric>Output</TableHead>
            <TableHead numeric title="Input that was read from the cache">
              Cached
            </TableHead>
            <TableHead numeric className="pr-0" title="Input that was written to the cache">
              Cache write
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map(({ label, rates }) => (
            <TableRow key={label} className="hover:bg-transparent">
              <TableCell className="pl-0 whitespace-normal">{label}</TableCell>
              <TableCell numeric>{rate(rates.input)}</TableCell>
              <TableCell numeric>{rate(rates.output)}</TableCell>
              <TableCell numeric>{rate(rates.cacheRead)}</TableCell>
              <TableCell numeric className="pr-0">
                {rate(rates.cacheWrite)}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <fieldset className="flex flex-wrap items-end gap-3 rounded-lg bg-muted/60 p-3">
        <legend className="sr-only">What one request costs</legend>
        <label htmlFor="cost-input" className="grid gap-1 text-xs text-muted-foreground">
          Input tokens
          <Input
            id="cost-input"
            inputMode="numeric"
            className="h-8 w-28 bg-card tabular-nums"
            value={input}
            onChange={(event) => setInput(event.target.value)}
          />
        </label>
        <label htmlFor="cost-output" className="grid gap-1 text-xs text-muted-foreground">
          Output tokens
          <Input
            id="cost-output"
            inputMode="numeric"
            className="h-8 w-28 bg-card tabular-nums"
            value={output}
            onChange={(event) => setOutput(event.target.value)}
          />
        </label>
        <p className="ml-auto text-right" aria-live="polite">
          <span className="block text-xs text-muted-foreground">One such request costs</span>
          <span className="font-display text-xl font-semibold tabular-nums">
            {cost < 0.01 ? `$${cost.toFixed(4)}` : money(Math.round(cost * 1_000_000))}
          </span>
        </p>
      </fieldset>
    </div>
  );
}

function YourUsage({ model, now }: { model: Model; now: number }) {
  const range = rangeOf("30", now);
  const filter = equals("model", model.name);
  const usage = useApi<UsageSummary>(
    withParams("/api/v1/usage/summary", { scope: "me", groupBy: "model", q: filter, from: range.from, to: range.to }),
  );
  return (
    <Section
      title="Your use of it"
      description="The last 30 days."
      aside={
        <Link
          href={searchHref(both(filter, since(range.from.slice(0, 10))))}
          className="text-sm underline-offset-4 hover:underline"
        >
          See the requests
        </Link>
      }
    >
      <Result from={usage} rows={2}>
        {({ items }) => {
          const row = items[0];
          if (!row) return <p className="text-muted-foreground">You haven't sent it a request in this time.</p>;
          return (
            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
              <Stat label="Spent" value={money(row.costMicros)} />
              <Stat
                label="Requests"
                value={count(row.requests)}
                hint={row.errors ? `${percent(row.errors / row.requests)} failed` : "None failed"}
              />
              <Stat label="Time to first byte" value={duration(row.firstByteMillis / row.requests)} hint="On average" />
              <Stat label="Time to finish" value={duration(row.durationMillis / row.requests)} hint="On average" />
            </div>
          );
        }}
      </Result>
    </Section>
  );
}

function UseIt({ model }: { model: Model }) {
  const connect = useApi<Discovery>("/api/v1/connect");
  const gateway = gatewayOf(connect.data?.gateway);
  return (
    <Section
      title="Use it"
      description={
        <>
          These work once your machine is set up.{" "}
          <Link href="/connect" className="underline underline-offset-4">
            Connect
          </Link>{" "}
          shows how, in two commands.
        </>
      }
    >
      <Tabs defaultValue="claude">
        <TabsList>
          <TabsTrigger value="claude">Claude Code</TabsTrigger>
          <TabsTrigger value="codex">Codex</TabsTrigger>
          <TabsTrigger value="curl">curl</TabsTrigger>
          <TabsTrigger value="python">Python</TabsTrigger>
        </TabsList>
        <TabsContent value="claude" className="space-y-2">
          <Code text={claudeCode(model)} what="the command" label="Terminal" />
          <p className="text-muted-foreground">Or type /model inside Claude Code and pick it from the list.</p>
        </TabsContent>
        <TabsContent value="codex" className="space-y-2">
          <Code text={codex(model)} what="the command" label="Terminal" />
          <p className="text-muted-foreground">Or type /model inside Codex. The list comes from the gateway.</p>
        </TabsContent>
        <TabsContent value="curl">
          <Code text={curl(gateway, model)} what="the request" label="Terminal" />
        </TabsContent>
        <TabsContent value="python">
          <Code text={python(gateway, model)} what="the script" label="hello.py" />
        </TabsContent>
      </Tabs>
    </Section>
  );
}
