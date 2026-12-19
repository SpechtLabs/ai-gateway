"use client";

import { Check, Copy, TriangleAlert } from "lucide-react";
import { useState } from "react";
import { PageHeader, Result, Section } from "@/components/states";
import { Button } from "@/components/ui/button";
import { useApi } from "@/lib/api/hooks";
import type { Config } from "@/lib/api/types.gen";

export function ConfigView() {
  const config = useApi<Config>("/api/v1/config");
  return (
    <>
      <PageHeader title="Config">
        <span className="text-ink-soft">Read only. A change needs a new revision.</span>
      </PageHeader>
      <Result from={config} rows={16}>
        {({ yaml, warnings }) => (
          <>
            {warnings.length > 0 && (
              <Section title={warnings.length === 1 ? "1 warning" : `${warnings.length} warnings`}>
                <ul className="space-y-1">
                  {warnings.map((warning) => (
                    <li key={warning} className="flex gap-2">
                      <TriangleAlert aria-hidden className="mt-0.5 size-3.5 shrink-0 text-warning" />
                      {warning}
                    </li>
                  ))}
                </ul>
              </Section>
            )}
            <Section title="Loaded config" aside={<CopyButton text={yaml} />}>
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
    <pre tabIndex={0} className="overflow-x-auto border-y border-line py-2 font-mono leading-5">
      {lines.map((line, index) => {
        const [, before = "", key = "", rest = line] = /^(\s*(?:- )?)([\w.-]+:)(.*)$/.exec(line) ?? [];
        return (
          // biome-ignore lint/suspicious/noArrayIndexKey: lines have no other identity and don't move.
          <div key={index} className="flex">
            <span className="w-10 shrink-0 pr-4 text-right text-ink-soft select-none" aria-hidden>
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
      variant="ghost"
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
