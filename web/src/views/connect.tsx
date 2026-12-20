"use client";

import Link from "next/link";
import type { ReactNode } from "react";
import { Code, CopyButton } from "@/components/copy";
import { PageHeader, Result, Section } from "@/components/states";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useApi } from "@/lib/api/hooks";
import type { Discovery, ModelList } from "@/lib/api/types.gen";
import { formatNames } from "@/lib/models";
import { claudeSettings, codexConfig, curl, gatewayOf, python } from "@/lib/snippets";

export function ConnectView() {
  const connect = useApi<Discovery>("/api/v1/connect");
  const models = useApi<ModelList>("/api/v1/models");

  return (
    <>
      <PageHeader
        title="Connect"
        description="Point your tools at the gateway. After two commands your coding agents use its models, and no file on your computer holds a key."
      />
      <Result from={connect} rows={8}>
        {(discovery) => {
          const gateway = gatewayOf(discovery.gateway);
          const example = models.data?.items.find(({ auto, formats }) => !auto && formats?.[0] === "messages") ??
            models.data?.items.find(({ auto }) => !auto) ?? { name: "claude-sonnet-5-5", formats: ["messages"] };
          return (
            <>
              <Section title="Set up this computer" description="You do this once on each computer you work on.">
                <ol className="max-w-3xl space-y-8">
                  <Step number={1} title="Get the aigw command">
                    <p className="text-muted-foreground">
                      It is one file. Download it for your system from the gateway's releases, or ask the people who run
                      the gateway where they keep it, and put it where your terminal finds commands.
                    </p>
                  </Step>
                  <Step number={2} title="Sign in">
                    <Code text={`aigw login ${gateway}`} what="the command" label="Terminal" />
                    <p className="text-muted-foreground">
                      {discovery.signIn
                        ? "Your browser opens and you sign in as usual. The session goes into the keychain of your system, not into a file."
                        : "Your browser opens and you sign in as usual."}
                    </p>
                    <p className="text-muted-foreground">
                      On a machine without a browser, as over SSH or in a container, add{" "}
                      <code className="font-mono text-foreground">--device</code>. The command then shows a code that
                      you type in on your phone or laptop.
                    </p>
                    {!discovery.signIn && (
                      <div className="rounded-sm bg-warning-wash p-4">
                        <p className="font-bold">This gateway doesn't say where to sign in</p>
                        <p>
                          Add --issuer and --client-id to the command, with the values of the place you sign in at. An
                          operator can spare everyone this by setting auth.cli in the configuration.
                        </p>
                      </div>
                    )}
                  </Step>
                  <Step number={3} title="Connect your coding agents">
                    <Code text="aigw setup" what="the command" label="Terminal" />
                    <p className="text-muted-foreground">
                      This writes the gateway into the settings of every program below that it finds on this computer,
                      and leaves everything else in them alone. It keeps a copy of each file as it was. To connect one
                      before its first start, name it, as in{" "}
                      <code className="font-mono text-foreground">aigw setup codex</code>.
                    </p>
                  </Step>
                  <Step number={4} title="Check that it works">
                    <Code text="aigw status" what="the command" label="Terminal" />
                    <p className="text-muted-foreground">
                      This says whether you are signed in, whether the gateway answers, and which of your agents are
                      connected to it. Run it first when something stops working.
                    </p>
                  </Step>
                </ol>
              </Section>

              <Section
                title="The programs setup connects"
                description="After setup, start the program the way its line says. The last four keep the list of models in their file, so run setup again when your models change."
              >
                <dl className="max-w-4xl">
                  {programs.map(({ name, start, note }) => (
                    <div
                      key={name}
                      className="grid gap-x-6 gap-y-1 border-b py-3 first:pt-0 sm:grid-cols-[9rem_minmax(0,1fr)]"
                    >
                      <dt className="font-bold">{name}</dt>
                      <dd className="text-pretty">
                        {start} <span className="text-muted-foreground">{note}</span>
                      </dd>
                    </div>
                  ))}
                </dl>
                <details className="mt-6 max-w-4xl">
                  <summary className="link w-fit cursor-pointer">Why Kilo Code and Zed start with aigw run</summary>
                  <p className="mt-2 max-w-prose text-muted-foreground">
                    The other four run <code className="font-mono">aigw token</code> themselves whenever they need a
                    token. Kilo Code and Zed can only read one from their environment when they start, so{" "}
                    <code className="font-mono">aigw run</code> hands them a fresh one. That token ends when your
                    sign-in service says, often after an hour. When the program then reports a 401, close it and start
                    it the same way again.
                  </p>
                </details>
                <details className="mt-3 max-w-4xl">
                  <summary className="link w-fit cursor-pointer">What setup writes for Claude Code and Codex</summary>
                  <p className="mt-2 mb-4 max-w-prose text-muted-foreground">
                    For checking, or for doing it by hand. Only the address and the way to get a token are fixed. The
                    models come from the gateway each time. <code className="font-mono">aigw setup --dry-run</code>{" "}
                    shows the lines for every program without writing them.
                  </p>
                  <Tabs defaultValue="claude">
                    <TabsList>
                      <TabsTrigger value="claude">Claude Code</TabsTrigger>
                      <TabsTrigger value="codex">Codex</TabsTrigger>
                    </TabsList>
                    <TabsContent value="claude" className="space-y-3">
                      <Code text={claudeSettings(gateway)} what="the settings" label="~/.claude/settings.json" />
                      <p className="text-muted-foreground">
                        Claude Code finds the Claude models by itself. It ignores other names in the gateway's list, so
                        setup adds those to its model picker one by one.
                      </p>
                    </TabsContent>
                    <TabsContent value="codex" className="space-y-3">
                      <Code text={codexConfig(gateway)} what="the configuration" label="~/.codex/config.toml" />
                      <p className="text-muted-foreground">
                        Codex reads every model from the gateway, with the one your operator made the default on top. It
                        only does so over https.
                      </p>
                    </TabsContent>
                  </Tabs>
                </details>
              </Section>

              <Section
                title="Your own code"
                description={
                  <>
                    Any SDK works when you give it the gateway's address and a token from{" "}
                    <code className="font-mono">aigw token</code>. Pick a model on the{" "}
                    <Link href="/models" className="link text-foreground">
                      Models
                    </Link>{" "}
                    page.
                  </>
                }
              >
                <div className="space-y-6">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>Format</TableHead>
                        <TableHead>Address</TableHead>
                        <TableHead className="max-md:hidden">For</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {(discovery.formats ?? []).map((format) => (
                        <TableRow key={format}>
                          <TableCell className="font-semibold">{formatNames[format]?.label ?? format}</TableCell>
                          <TableCell className="whitespace-normal">
                            <code className="font-mono text-sm">
                              <Breakable text={`${gateway}${formatNames[format]?.path ?? ""}`} />
                            </code>
                          </TableCell>
                          <TableCell className="whitespace-normal text-muted-foreground max-md:hidden">
                            {formatNames[format]?.about}
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                  <p className="text-muted-foreground">
                    Every model answers in every format. The gateway translates when the provider speaks another one.
                  </p>
                  <div className="max-w-3xl space-y-3">
                    <Code text="aigw setup --env" what="the command" label="Terminal" />
                    <p className="text-muted-foreground">
                      This prints the address and a token as the variables that the SDKs of Anthropic and OpenAI read,
                      for any other program. It writes nothing. The token in them ends after about an hour, so set them
                      where you start the program and not in your shell's profile.
                    </p>
                  </div>
                  <Tabs defaultValue="curl">
                    <TabsList>
                      <TabsTrigger value="curl">curl</TabsTrigger>
                      <TabsTrigger value="python">Python</TabsTrigger>
                    </TabsList>
                    <TabsContent value="curl">
                      <Code text={curl(gateway, example)} what="the request" label="Terminal" />
                    </TabsContent>
                    <TabsContent value="python">
                      <Code text={python(gateway, example)} what="the script" label="hello.py" />
                    </TabsContent>
                  </Tabs>
                </div>
              </Section>

              <Section
                title="Your budget in the status line"
                description="One line for the status line of a coding agent: what you spent of the budget closest to its limit, and when it starts over."
              >
                <div className="max-w-3xl space-y-3">
                  <Code text="aigw usage get --output statusline" what="the command" label="Terminal" />
                  <p className="text-muted-foreground">
                    Give this command to the status line setting of your agent. It asks the gateway at most once in
                    three minutes, and prints nothing while you are signed out.
                  </p>
                </div>
              </Section>

              <Section
                title="For other tools"
                description="What a program needs to sign in by itself. Programs that haven't signed in yet can read these values at /.well-known/ai-gateway, and nothing else."
              >
                <dl className="grid max-w-3xl grid-cols-[8rem_minmax(0,1fr)] items-center gap-x-4 gap-y-1">
                  <Value name="Gateway" text={gateway} />
                  {discovery.signIn && (
                    <>
                      <Value name="Issuer" text={discovery.signIn.issuer} />
                      <Value name="Client ID" text={discovery.signIn.clientId} />
                      <Value name="Scopes" text={discovery.signIn.scopes.join(" ")} />
                      <Value
                        name="Token to send"
                        text={discovery.signIn.token === "id" ? "The ID token" : "The access token"}
                        plain
                      />
                    </>
                  )}
                  {discovery.version && <Value name="Version" text={discovery.version} plain />}
                </dl>
              </Section>
            </>
          );
        }}
      </Result>
    </>
  );
}

const run = (program: string) => (
  <>
    Start it with <code className="font-mono">aigw run -- {program}</code>.
  </>
);

/** The programs of pkg/clients/setup, in its order, each with how to start it and the one thing to know. */
const programs: { name: string; start: ReactNode; note: string }[] = [
  {
    name: "Claude Code",
    start: "Start it again and type /model.",
    note: "It asks the gateway for its models at every start.",
  },
  {
    name: "Codex",
    start: "Start it again and type /model.",
    note: "It asks the gateway for its models, and only does so over https.",
  },
  {
    name: "OpenCode",
    start: "Start it again and type /models.",
    note: "The models are listed as aigw/name. It needs OpenCode 2.6 or later.",
  },
  {
    name: "Kilo Code",
    start: run("kilo"),
    note: "For its extension in VS Code, start code the same way.",
  },
  {
    name: "Pi",
    start: "Start it again and pick a model.",
    note: "It gets a fresh token for every request.",
  },
  {
    name: "Zed",
    start: run("zed"),
    note: "Quit it first. Don't paste a token into its settings window.",
  },
];

function Step({ number, title, children }: { number: number; title: string; children: ReactNode }) {
  return (
    <li className="grid grid-cols-[2.5rem_minmax(0,1fr)] gap-x-3 sm:grid-cols-[3.5rem_minmax(0,1fr)]">
      <span aria-hidden className="text-5xl leading-[0.85] font-extrabold tabular-nums sm:text-6xl">
        {number}
      </span>
      <div className="min-w-0 space-y-3">
        <h3 className="text-lg leading-tight font-bold">{title}</h3>
        {children}
      </div>
    </li>
  );
}

/**
 * A long address or ID that may wrap after a slash, a dot or a hyphen, and
 * nowhere else unless one part alone is wider than the line.
 */
function Breakable({ text }: { text: string }) {
  const parts = text.split(/(?<=[/.-])(?=[^/])/);
  return (
    <span className="[overflow-wrap:anywhere]">
      {parts.map((part, index) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: the parts of one text never change order.
        <span key={index}>
          {index > 0 && <wbr />}
          {part}
        </span>
      ))}
    </span>
  );
}

function Value({ name, text, plain = false }: { name: string; text: string; plain?: boolean }) {
  return (
    <>
      <dt className="text-muted-foreground">{name}</dt>
      <dd className="flex min-w-0 items-start gap-1">
        {plain ? (
          text
        ) : (
          <code className="min-w-0 font-mono text-sm">
            <Breakable text={text} />
          </code>
        )}
        {!plain && <CopyButton text={text} what={`the ${name.toLowerCase()}`} />}
      </dd>
    </>
  );
}
