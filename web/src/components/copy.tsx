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
      variant={children ? "outline" : "ghost"}
      size={children ? "sm" : "icon-sm"}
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
      {children}
    </Button>
  );
}

/** Text to paste somewhere else: a command, a file or a request. */
export function Code({ text, what, label }: { text: string; what: string; label?: string }) {
  return (
    <figure className="overflow-hidden rounded-lg border bg-muted/50">
      <figcaption className="flex items-center justify-between gap-2 border-b bg-muted/60 py-1 pr-1 pl-3 text-xs text-muted-foreground">
        <span className="truncate font-mono">{label ?? what}</span>
        <CopyButton text={text} what={what} />
      </figcaption>
      <pre
        // biome-ignore lint/a11y/noNoninteractiveTabindex: a long line scrolls, and keys must reach it.
        tabIndex={0}
        className="overflow-x-auto p-3 font-mono text-[0.8125rem] leading-relaxed outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
      >
        <code>{text}</code>
      </pre>
    </figure>
  );
}
