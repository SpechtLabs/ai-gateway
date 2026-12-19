"use client";

import { TriangleAlert } from "lucide-react";
import Link from "next/link";
import type { ReactNode } from "react";
import { Code, CopyButton } from "@/components/copy";
import { PageHeader, Result, Section } from "@/components/states";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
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
        description="Point your tools at the gateway. After two commands, Claude Code and Codex ask it which models you may use."
      />
      <Result from={connect} rows={8}>
        {(discovery) => {
          const gateway = gatewayOf(discovery.gateway);
          const example = models.data?.items.find(({ auto, formats }) => !auto && formats?.[0] === "messages") ??
            models.data?.items.find(({ auto }) => !auto) ?? { name: "claude-sonnet-5-5", formats: ["messages"] };
          return (
            <>
              <Section
                title="Set up this machine"
                description="Once per machine. Nothing here holds a key: you sign in with your own account."
              >
                <ol className="space-y-5">
                  <Step number={1} title="Get the aigw command">
                    <p className="text-muted-foreground">
                      It is one file. Download it for your system from the gateway's releases, or ask your platform team
                      where they keep it, and put it on your PATH.
                    </p>
                  </Step>
                  <Step number={2} title="Sign in">
                    <Code text={`aigw login ${gateway}`} what="the command" label="Terminal" />
                    <p className="text-muted-foreground">
                      {discovery.signIn
                        ? "Your browser opens and you sign in as usual. The session goes into the keychain of your system, not into a file."
                        : "Your browser opens and you sign in as usual."}
                    </p>
                    {!discovery.signIn && (
                      <Alert>
                        <TriangleAlert aria-hidden />
                        <AlertTitle>This gateway doesn't say where to sign in</AlertTitle>
                        <AlertDescription>
                          Add --issuer and --client-id to the command, with the values of your identity provider. An
                          operator can spare everyone this by setting auth.cli in the configuration.
                        </AlertDescription>
                      </Alert>
                    )}
                  </Step>
                  <Step number={3} title="Connect your coding agents">
                    <Code text="aigw setup" what="the command" label="Terminal" />
                    <p className="text-muted-foreground">
                      This writes the gateway into the settings of Claude Code and Codex and leaves everything else in
                      them alone. It keeps a copy of each file as it was. Start the agent again, type /model, and the
                      gateway's models are there.
                    </p>
                  </Step>
                </ol>
              </Section>

              <Section
                title="What setup writes"
                description="For checking, or for doing it by hand. Only the address and the way to get a token are fixed. The models come from the gateway each time."
              >
                <Tabs defaultValue="claude">
                  <TabsList>
                    <TabsTrigger value="claude">Claude Code</TabsTrigger>
                    <TabsTrigger value="codex">Codex</TabsTrigger>
                  </TabsList>
                  <TabsContent value="claude" className="space-y-2">
                    <Code text={claudeSettings(gateway)} what="the settings" label="~/.claude/settings.json" />
                    <p className="text-muted-foreground">
                      Claude Code finds the Claude models by itself. It ignores other names in the gateway's list, so
                      setup adds those to its model picker one by one.
                    </p>
                  </TabsContent>
                  <TabsContent value="codex" className="space-y-2">
                    <Code text={codexConfig(gateway)} what="the configuration" label="~/.codex/config.toml" />
                    <p className="text-muted-foreground">
                      Codex reads every model from the gateway, with the one your operator made the default on top. It
                      only does so over https.
                    </p>
                  </TabsContent>
                </Tabs>
              </Section>

              <Section
                title="Your own code"
                description={
                  <>
                    Any SDK works when you give it the gateway's address and a token from{" "}
                    <code className="font-mono">aigw token</code>. Pick a model on the{" "}
                    <Link href="/models" className="underline underline-offset-4">
                      Models
                    </Link>{" "}
                    page.
                  </>
                }
              >
                <div className="space-y-4">
                  <Table>
                    <TableHeader>
                      <TableRow className="hover:bg-transparent">
                        <TableHead className="pl-0">Format</TableHead>
                        <TableHead>Address</TableHead>
                        <TableHead className="max-md:hidden">For</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {(discovery.formats ?? []).map((format) => (
                        <TableRow key={format} className="hover:bg-transparent">
                          <TableCell className="pl-0">{formatNames[format]?.label ?? format}</TableCell>
                          <TableCell>
                            <code className="font-mono text-xs">
                              {gateway}
                              {formatNames[format]?.path ?? ""}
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
                title="For other tools"
                description="What a program needs to sign in by itself. The gateway serves the addresses and the sign-in at /.well-known/ai-gateway, and nothing else, to programs that haven't signed in yet."
              >
                <dl className="grid grid-cols-[8rem_minmax(0,1fr)] items-center gap-x-4 gap-y-1.5">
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

function Step({ number, title, children }: { number: number; title: string; children: ReactNode }) {
  return (
    <li className="grid grid-cols-[1.75rem_minmax(0,1fr)] gap-x-3">
      <span
        aria-hidden
        className="flex size-7 items-center justify-center rounded-full bg-primary font-display text-sm font-semibold text-primary-foreground"
      >
        {number}
      </span>
      <div className="min-w-0 space-y-2">
        <h3 className="pt-0.5 font-medium">{title}</h3>
        {children}
      </div>
    </li>
  );
}

function Value({ name, text, plain = false }: { name: string; text: string; plain?: boolean }) {
  return (
    <>
      <dt className="text-muted-foreground">{name}</dt>
      <dd className="flex min-w-0 items-center gap-1">
        {plain ? text : <code className="truncate font-mono text-[0.8125rem]">{text}</code>}
        {!plain && <CopyButton text={text} what={`the ${name.toLowerCase()}`} />}
      </dd>
    </>
  );
}
