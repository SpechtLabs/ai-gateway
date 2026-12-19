"use client";

import { Check, Copy, TriangleAlert } from "lucide-react";
import { useState } from "react";
import { PageHeader, Result, Section } from "@/components/states";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { useApi } from "@/lib/api/hooks";
import type { Config } from "@/lib/api/types.gen";

export function ConfigView() {
  const config = useApi<Config>("/api/v1/config");
  return (
    <>
      <PageHeader
        title="Config"
        description="What the gateway loaded, without secrets. A change needs a new revision."
      />
      <Result from={config} rows={16}>
        {({ yaml, warnings }) => (
          <>
            {warnings.length > 0 && (
              <Alert>
                <TriangleAlert aria-hidden className="text-warning" />
                <AlertTitle>{warnings.length === 1 ? "1 warning" : `${warnings.length} warnings`}</AlertTitle>
                <AlertDescription>
                  <ul className="list-disc space-y-1 pl-4">
                    {warnings.map((warning) => (
                      <li key={warning}>{warning}</li>
                    ))}
                  </ul>
                </AlertDescription>
              </Alert>
            )}
            <Section title="Loaded config" description="Read only" aside={<CopyButton text={yaml} />} flush>
              <Yaml text={yaml} />
            </Section>
          </>
        )}
      </Result>
    </>
  );
}

function Yaml({ text }: { text: string }) {
  const lines = text.trimEnd().split("\n");
  return (
    // biome-ignore lint/a11y/noNoninteractiveTabindex: the keyboard needs it to scroll sideways.
    <pre tabIndex={0} className="overflow-x-auto bg-muted/40 py-3 font-mono text-[0.8125rem] leading-5">
      {lines.map((line, index) => {
        const [, before = "", key = "", rest = line] = /^(\s*(?:- )?)([\w.-]+:)(.*)$/.exec(line) ?? [];
        return (
          // biome-ignore lint/suspicious/noArrayIndexKey: lines have no other identity and don't move.
          <div key={index} className="flex">
            <span className="w-12 shrink-0 pr-4 text-right text-muted-foreground/70 select-none" aria-hidden>
              {index + 1}
            </span>
            <code>
              {before}
              <span className="font-semibold">{key}</span>
              {rest}
            </code>
          </div>
        );
      })}
    </pre>
  );
}

function CopyButton({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <Button
      variant="outline"
      size="sm"
      onClick={async () => {
        await navigator.clipboard.writeText(text);
        setCopied(true);
        setTimeout(() => setCopied(false), 2_000);
      }}
    >
      {copied ? <Check aria-hidden /> : <Copy aria-hidden />}
      <span aria-live="polite">{copied ? "Copied" : "Copy"}</span>
    </Button>
  );
}
