"use client";

import { CalendarClock, Lock } from "lucide-react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { type ReactNode, useState } from "react";
import { Code, CopyButton } from "@/components/copy";
import { RouteRail } from "@/components/route-rail";
import { Empty, ErrorNote, Figure, Loading, PageHeader, Result, Section } from "@/components/states";
import { Support } from "@/components/support";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { LineDisc, ModelSwatch } from "@/components/values";
import { withParams } from "@/lib/api/client";
import { useApi } from "@/lib/api/hooks";
import type { AutoModel, Discovery, Model, ModelList, ModelPrice, UsageSummary } from "@/lib/api/types.gen";
import { both, equals, since } from "@/lib/filter/language";
import { compact, count, dayLabel, duration, money, percent } from "@/lib/format";
import { type Availability, availability, formatNames, rate, requestCost } from "@/lib/models";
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
      <Empty title="This link names no model">
        Open one from the <Link href="/models">list of models</Link>.
      </Empty>
    );
  }
  if (models.error && !models.data) return <ErrorNote error={models.error} retry={models.reload} />;
  if (!models.data) return <Loading rows={8} />;

  const called = models.data.items.find((item) => item.name === name || item.aliases?.includes(name));
  // An alias listed on its own leads to the model behind it, which has the price and the route.
  const model = (called?.aliasOf && models.data.items.find((item) => item.name === called.aliasOf)) || called;
  if (!model) {
    return (
      <Empty title={`There is no model called ${name}`}>
        It may have been retired, or it belongs to a group you aren't in. See the{" "}
        <Link href="/models">list of models</Link>.
      </Empty>
    );
  }
  return (
    <>
      {model.name !== name && (
        <p className="mb-4 text-muted-foreground">
          <code className="font-mono text-foreground">{name}</code> is another name for this model.
        </p>
      )}
      <Details model={model} all={models.data.items} now={now} />
    </>
  );
}

const statusLead: Record<Availability, string> = {
  open: "You can use it now.",
  locked: "You can't use this model yet.",
  degraded: "It runs at its second provider after errors at the first. Your requests still work.",
  down: "It doesn't answer right now: every provider that runs it failed. The gateway keeps trying.",
};

function Details({ model, all, now }: { model: Model; all: Model[]; now: number }) {
  const state = availability(model, now);
  return (
    <>
      <PageHeader
        back={{ href: "/models", label: "Models" }}
        title={
          <span className="flex items-center gap-3 sm:gap-4">
            <LineDisc model={model.name} className="size-6 sm:size-8" />
            {model.displayName || model.name}
          </span>
        }
        lead={
          <span className={state === "down" ? "text-critical" : state === "degraded" ? "text-warning" : undefined}>
            {model.auto && state === "open"
              ? "A router: it picks one of several models for each conversation."
              : statusLead[state]}
          </span>
        }
        description={model.description}
      />

      <dl className="-mt-4 grid max-w-3xl grid-cols-[9rem_minmax(0,1fr)] gap-x-4 gap-y-1">
        <Row name="Name to use">
          <span className="flex flex-wrap items-center gap-x-1">
            <code className="font-mono">{model.name}</code>
            <CopyButton text={model.name} what="the model ID" />
          </span>
        </Row>
        {model.aliases?.length ? <Row name="Also answers to">{model.aliases.join(", ")}</Row> : null}
        {!model.auto && <Row name="Made by">{model.vendor || "Not stated"}</Row>}
        {model.retires && (
          <Row name="Retires">
            <Badge variant="warning">
              <CalendarClock aria-hidden />
              {dayLabel(model.retires)}
            </Badge>{" "}
            <span className="text-muted-foreground">After that day it answers no more requests.</span>
          </Row>
        )}
      </dl>

      {!model.allowed && <Locked model={model} />}

      {model.auto ? (
        <Section
          title="How it picks"
          description="The first request of a conversation decides. Later requests stay with that model, so that what it has already read can be reused."
        >
          <AutoRules auto={model.auto} all={all} />
        </Section>
      ) : (
        <Section
          title="Where it runs"
          description={
            (model.route?.length ?? 0) > 1
              ? "Requests go to the first provider. When it fails or its quota is full, the gateway moves on to the next without you noticing."
              : "One provider runs this model, so nothing takes over when it fails."
          }
        >
          <RouteRail route={model.route ?? []} now={now} model={model.name} />
        </Section>
      )}

      {!model.auto && (
        <div className="grid gap-10 xl:grid-cols-2">
          <Section title="What it can do">
            <dl className="grid grid-cols-[9rem_minmax(0,1fr)] gap-x-4 gap-y-2">
              <Row name="Reads up to">
                {model.contextWindow ? `${count(model.contextWindow)} tokens at once` : "Not stated"}
              </Row>
              <Row name="Longest answer">{model.maxOutput ? `${count(model.maxOutput)} tokens` : "Not stated"}</Row>
              <Row name="Web search">{model.webSearch ? "Yes, through the provider or the gateway" : "No"}</Row>
              <Row name="Open to">
                {model.everyone
                  ? "Everyone who can sign in"
                  : model.grantedTo?.length
                    ? `The groups ${model.grantedTo.join(", ")}`
                    : "Nobody yet"}
              </Row>
              <Row name="Formats">
                <ul className="space-y-1">
                  {(model.formats ?? []).map((format, index) => (
                    <li key={format}>
                      <code className="font-mono text-sm">{formatNames[format]?.path ?? format}</code>{" "}
                      <span className="text-muted-foreground">
                        {index === 0 ? "its own" : "translated by the gateway"}
                      </span>
                    </li>
                  ))}
                </ul>
              </Row>
            </dl>
          </Section>
          {model.price ? (
            <Section title="What it costs" description="US dollars for a million tokens, as your budget counts them.">
              <Price price={model.price} />
            </Section>
          ) : (
            <Section title="What it costs">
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
    <div className="grid max-w-3xl grid-cols-[auto_minmax(0,1fr)] gap-x-3 rounded-sm bg-muted p-4">
      <Lock aria-hidden className="mt-0.5 size-5" />
      <div>
        <p className="font-bold">How to get access</p>
        <p>
          {model.grantedTo?.length ? (
            <>
              It is open to {model.grantedTo.length === 1 ? "the group" : "the groups"}{" "}
              <strong className="font-bold">{model.grantedTo.join(", ")}</strong>. Ask{" "}
              <Support otherwise="whoever manages groups where you sign in" /> to add you to{" "}
              {model.grantedTo.length === 1 ? "it" : "one of them"}, then sign in here again.
            </>
          ) : (
            <>
              No group may use it at the moment. Ask <Support otherwise="the people who run the gateway" />.
            </>
          )}
        </p>
      </div>
    </div>
  );
}

function AutoRules({ auto, all }: { auto: AutoModel; all: Model[] }) {
  const label = (name: string) => all.find((item) => item.name === name)?.displayName || name;
  const rules = auto.rules ?? [];
  return (
    <ol className="max-w-3xl">
      {rules.map((rule) => {
        const when = [
          rule.maxPromptBytes !== undefined && `the prompt is shorter than ${compact(rule.maxPromptBytes)} bytes`,
          rule.tools === true && "it brings tools",
          rule.tools === false && "it brings no tools",
          rule.effort?.length && `the effort is ${rule.effort.join(" or ")}`,
        ].filter(Boolean);
        return (
          <li key={JSON.stringify(rule)} className="grid gap-x-6 border-b py-3 sm:grid-cols-[minmax(0,1fr)_16rem]">
            <span>When {when.join(" and ") || "anything is asked"}</span>
            <Link href={modelHref(rule.model)} className="link font-bold">
              <ModelSwatch model={rule.model} />
              {label(rule.model)}
            </Link>
          </li>
        );
      })}
      <li className="grid gap-x-6 py-3 sm:grid-cols-[minmax(0,1fr)_16rem]">
        <span>{rules.length ? "In every other case" : "Always"}</span>
        <Link href={modelHref(auto.default)} className="link font-bold">
          <ModelSwatch model={auto.default} />
          {label(auto.default)}
        </Link>
      </li>
    </ol>
  );
}

type Rates = Pick<ModelPrice, "input" | "output" | "cacheRead" | "cacheWrite">;

const kinds: { name: string; about: string; of: (rates: Rates) => number }[] = [
  { name: "Input", about: "what it reads for the first time", of: (rates) => rates.input },
  { name: "Output", about: "what it writes, thinking included", of: (rates) => rates.output },
  { name: "Reused input", about: "what it has read before and the provider kept", of: (rates) => rates.cacheRead },
  {
    name: "Kept for reuse",
    about: "input the provider keeps for five minutes, to reuse it",
    of: (rates) => rates.cacheWrite,
  },
];

function Price({ price }: { price: ModelPrice }) {
  const [input, setInput] = useState("20000");
  const [output, setOutput] = useState("1500");
  if (price.free) return <p>Requests to this model are free. They don't count against any budget.</p>;
  const tokens = (text: string) => Math.max(0, Number.parseInt(text.replace(/\D/g, ""), 10) || 0);
  const cost = requestCost(price, tokens(input), tokens(output));
  const rows = [
    { label: price.tiers?.length ? "Usual price" : "Price", rates: price },
    ...(price.tiers ?? []).map((tier) => ({
      label: `Prompts over ${compact(tier.aboveInputTokens)} tokens`,
      rates: tier,
    })),
  ];
  return (
    <div className="space-y-4">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>A million tokens of</TableHead>
            {rows.map(({ label }) => (
              <TableHead key={label} numeric className="whitespace-normal">
                {label}
              </TableHead>
            ))}
          </TableRow>
        </TableHeader>
        <TableBody>
          {kinds.map(({ name, about, of }) => (
            <TableRow key={name}>
              <TableCell className="whitespace-normal">
                <span className="font-semibold">{name}</span>
                <span className="block text-sm text-muted-foreground">{about}</span>
              </TableCell>
              {rows.map(({ label, rates }) => (
                <TableCell key={label} numeric className="align-top">
                  {rate(of(rates))}
                </TableCell>
              ))}
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <fieldset className="flex flex-wrap items-end gap-4">
        <legend className="sr-only">What one request costs</legend>
        <label htmlFor="cost-input" className="grid gap-1 text-sm">
          A request that reads
          <Input
            id="cost-input"
            inputMode="numeric"
            className="w-28 tabular-nums"
            value={input}
            onChange={(event) => setInput(event.target.value)}
          />
        </label>
        <label htmlFor="cost-output" className="grid gap-1 text-sm">
          and writes
          <Input
            id="cost-output"
            inputMode="numeric"
            className="w-28 tabular-nums"
            value={output}
            onChange={(event) => setOutput(event.target.value)}
          />
        </label>
        <p aria-live="polite">
          <span className="block text-sm">tokens costs</span>
          <span className="block h-9 text-2xl leading-9 font-extrabold tabular-nums">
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
    <Section title="Your use of it">
      <Result from={usage} rows={2}>
        {({ items }) => {
          const row = items[0];
          if (!row) return <p className="text-muted-foreground">You haven't sent it a request in the last 30 days.</p>;
          return (
            <p className="max-w-4xl text-lg leading-snug text-pretty">
              In the last 30 days you sent it <Figure>{count(row.requests)}</Figure>{" "}
              {row.requests === 1 ? "request" : "requests"} for <Figure>{money(row.costMicros)}</Figure>.{" "}
              {row.errors ? `${percent(row.errors / row.requests)} of them failed.` : "None failed."} On average the
              first words came after <Figure>{duration(row.firstByteMillis / row.requests)}</Figure> and the whole
              answer after <Figure>{duration(row.durationMillis / row.requests)}</Figure>.{" "}
              <Link href={searchHref(both(filter, since(range.from.slice(0, 10))))} className="link">
                See the requests
              </Link>
            </p>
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
          These work once your computer is set up.{" "}
          <Link href="/connect" className="link text-foreground">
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
        <TabsContent value="claude" className="space-y-3">
          <Code text={claudeCode(model)} what="the command" label="Terminal" />
          <p className="text-muted-foreground">Or type /model inside Claude Code and pick it from the list.</p>
        </TabsContent>
        <TabsContent value="codex" className="space-y-3">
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
