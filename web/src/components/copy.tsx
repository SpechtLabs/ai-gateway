"use client";

import { Check, Copy } from "lucide-react";
import { type ReactNode, useEffect, useState } from "react";
import { toast } from "@/components/toast";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

/** Puts text on the clipboard and says so. */
export async function copyText(text: string, what: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    toast(`Copied ${what}`);
    return true;
  } catch {
    toast("The browser didn't allow copying. Select the text instead.", "critical");
    return false;
  }
}

export function CopyButton({
  text,
  what,
  className,
  children,
}: {
  text: string;
  /** What was copied, for the confirmation: "the model ID". */
  what: string;
  className?: string;
  children?: ReactNode;
}) {
  const [done, setDone] = useState(false);
  useEffect(() => {
    if (!done) return;
    const timer = setTimeout(() => setDone(false), 1_600);
    return () => clearTimeout(timer);
  }, [done]);
  const Icon = done ? Check : Copy;
  return (
    <Button
      type="button"
      variant="ghost"
      size={children ? "xs" : "icon-xs"}
      className={cn(!children && "text-muted-foreground", className)}
      aria-label={children ? undefined : `Copy ${what}`}
      title={children ? undefined : `Copy ${what}`}
      onClick={async (event) => {
        event.preventDefault();
        event.stopPropagation();
        if (await copyText(text, what)) setDone(true);
      }}
    >
      <Icon aria-hidden />
      {children && (done ? "Copied" : children)}
    </Button>
  );
}

/** Text to paste somewhere else: a command, a file or a request. */
export function Code({ text, what, label }: { text: string; what: string; label?: string }) {
  return (
    <figure className="rounded-sm bg-muted">
      <figcaption className="flex items-center justify-between gap-2 pt-1.5 pr-1.5 pl-4 text-sm text-muted-foreground">
        <span className="truncate">{label ?? what}</span>
        <CopyButton text={text} what={what}>
          Copy
        </CopyButton>
      </figcaption>
      <pre
        // biome-ignore lint/a11y/noNoninteractiveTabindex: a long line scrolls, and keys must reach it.
        tabIndex={0}
        className="overflow-x-auto px-4 pt-1 pb-4 font-mono text-sm leading-relaxed focus-visible:outline-offset-[-3px] focus-visible:shadow-none"
      >
        <code>{text}</code>
      </pre>
    </figure>
  );
}
