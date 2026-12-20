"use client";

import { TriangleAlert } from "lucide-react";
import { useSearchParams } from "next/navigation";
import { useEffect, useRef } from "react";
import { CopyButton } from "@/components/copy";
import { PageHeader, Result, Section } from "@/components/states";
import { useApi } from "@/lib/api/hooks";
import type { Config } from "@/lib/api/types.gen";
import { lineOfPlace } from "@/lib/config-place";
import { cn } from "@/lib/utils";

export function ConfigView() {
  const config = useApi<Config>("/api/v1/config");
  // A link from another page names the place it means, such as `budgets.weekly`.
  const place = useSearchParams().get("at") ?? undefined;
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
              <Yaml text={yaml} place={place} />
            </Section>
          </>
        )}
      </Result>
    </>
  );
}

function Yaml({ text, place }: { text: string; place?: string }) {
  const lines = text.trimEnd().split("\n");
  const marked = place ? lineOfPlace(text, place) : undefined;
  const target = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (marked !== undefined) target.current?.scrollIntoView({ block: "center" });
  }, [marked]);
  return (
    <>
      {place && (
        <p className="mb-3" role="status">
          {marked === undefined ? (
            <>
              The file has no <code className="font-mono text-sm">{place}</code>.
            </>
          ) : (
            <>
              Line {marked + 1} is where <code className="font-mono text-sm">{place}</code> begins.
            </>
          )}
        </p>
      )}
      <pre
        // biome-ignore lint/a11y/noNoninteractiveTabindex: the keyboard needs it to scroll sideways.
        tabIndex={0}
        className="overflow-x-auto rounded-sm bg-muted py-4 font-mono text-sm leading-6 focus-visible:outline-offset-[-3px] focus-visible:shadow-none"
      >
        {lines.map((line, index) => {
          const [, before = "", key = "", rest = line] = /^(\s*(?:- )?)([\w.-]+:)(.*)$/.exec(line) ?? [];
          return (
            <div
              // biome-ignore lint/suspicious/noArrayIndexKey: lines have no other identity and don't move.
              key={index}
              ref={index === marked ? target : undefined}
              className={cn(
                "flex",
                index === marked && "bg-background font-bold shadow-[inset_3px_0_0_var(--foreground)]",
              )}
            >
              <span
                className={cn("w-12 shrink-0 pr-4 text-right select-none", index !== marked && "text-muted-foreground")}
                aria-hidden
              >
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
    </>
  );
}
