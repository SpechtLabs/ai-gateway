"use client";

import { TriangleAlert } from "lucide-react";
import { CopyButton } from "@/components/copy";
import { PageHeader, Result, Section } from "@/components/states";
import { useApi } from "@/lib/api/hooks";
import type { Config } from "@/lib/api/types.gen";

export function ConfigView() {
  const config = useApi<Config>("/api/v1/config");
  return (
    <>
      <PageHeader
        title="Configuration"
        description="What the gateway loaded when it started, without its secrets. To change it, deploy a new version of the file."
      />
      <Result from={config} rows={16}>
        {({ yaml, warnings }) => (
          <>
            {warnings.length > 0 && (
              <div className="grid max-w-4xl grid-cols-[auto_minmax(0,1fr)] gap-x-3 rounded-sm bg-warning-wash p-4">
                <TriangleAlert aria-hidden className="mt-0.5 size-5 text-warning" />
                <div>
                  <p className="font-bold">
                    {warnings.length === 1
                      ? "The gateway runs, but one thing looks wrong"
                      : `The gateway runs, but ${warnings.length} things look wrong`}
                  </p>
                  <ul className="mt-1 list-disc space-y-1 pl-4">
                    {warnings.map((warning) => (
                      <li key={warning}>{warning}</li>
                    ))}
                  </ul>
                </div>
              </div>
            )}
            <Section
              title="The file"
              aside={
                <CopyButton text={yaml} what="the configuration">
                  Copy all of it
                </CopyButton>
              }
            >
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
    <pre
      // biome-ignore lint/a11y/noNoninteractiveTabindex: the keyboard needs it to scroll sideways.
      tabIndex={0}
      className="overflow-x-auto rounded-sm bg-muted py-4 font-mono text-sm leading-6 focus-visible:outline-offset-[-3px] focus-visible:shadow-none"
    >
      {lines.map((line, index) => {
        const [, before = "", key = "", rest = line] = /^(\s*(?:- )?)([\w.-]+:)(.*)$/.exec(line) ?? [];
        return (
          // biome-ignore lint/suspicious/noArrayIndexKey: lines have no other identity and don't move.
          <div key={index} className="flex">
            <span className="w-12 shrink-0 pr-4 text-right text-muted-foreground select-none" aria-hidden>
              {index + 1}
            </span>
            <code>
              {before}
              <span className="font-bold">{key}</span>
              {rest}
            </code>
          </div>
        );
      })}
    </pre>
  );
}
