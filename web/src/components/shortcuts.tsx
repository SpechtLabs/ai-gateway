"use client";

import { useRouter } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import { useMe } from "@/components/session-context";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Kbd } from "@/components/ui/kbd";
import { useApi } from "@/lib/api/hooks";
import type { FilterPropertyList } from "@/lib/api/types.gen";
import { destinations } from "@/lib/navigation";
import { cn } from "@/lib/utils";

const chordMillis = 1_200;
const openEvent = "aigw:shortcuts";

/** Marks the element of a table row that j and k move to. */
export const rowTarget = { "data-row-target": "" };

/** Opens the help from anywhere. */
export function openShortcuts() {
  document.dispatchEvent(new Event(openEvent));
}

export function Shortcuts() {
  const router = useRouter();
  const { canView } = useMe();
  const [open, setOpen] = useState(false);
  const chordUntil = useRef(0);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.metaKey || event.ctrlKey || event.altKey || event.defaultPrevented) return;
      const target = event.target as HTMLElement;
      if (target.closest("input, textarea, select, [role=dialog], [role=menu], [contenteditable]")) return;

      if (Date.now() < chordUntil.current) {
        chordUntil.current = 0;
        const destination = destinations.find(({ key, admin }) => key === event.key && (canView || !admin));
        if (destination) {
          event.preventDefault();
          router.push(destination.href);
        }
        return;
      }

      if (event.key === "g") {
        chordUntil.current = Date.now() + chordMillis;
      } else if (event.key === "?") {
        setOpen(true);
      } else if (event.key === "/") {
        const input = document.querySelector<HTMLInputElement>("[data-filter-input]");
        event.preventDefault();
        if (input) input.focus();
        else router.push("/sessions");
      } else if (event.key === "j" || event.key === "k") {
        moveRow(event.key === "j" ? 1 : -1);
      }
    };
    const onOpen = () => setOpen(true);
    document.addEventListener("keydown", onKeyDown);
    document.addEventListener(openEvent, onOpen);
    return () => {
      document.removeEventListener("keydown", onKeyDown);
      document.removeEventListener(openEvent, onOpen);
    };
  }, [router, canView]);

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>Keys and filters</DialogTitle>
          <DialogDescription>
            Every list works without a mouse, and every list takes the same filters.
          </DialogDescription>
        </DialogHeader>
        {open && <Help canView={canView} />}
      </DialogContent>
    </Dialog>
  );
}

const operators: [string, string][] = [
  ["== !=", "is, is not. Text ignores case"],
  ["> < >= <=", "for numbers, durations and times"],
  ["contains", "text has this part, or a list this entry"],
  ["in", 'one of a list: client in ["codex", "zed"]'],
  ["startswith endswith", "the beginning or the end of text"],
  ["like", 'a pattern: model like "claude-*"'],
  ["&& || !", "and, or, not. Parentheses group"],
  ["ago(1h) now()", "times. Durations are 30s, 5m, 2h, 7d"],
];

function Help({ canView }: { canView: boolean }) {
  const properties = useApi<FilterPropertyList>("/api/v1/filter/properties").data?.items ?? [];
  return (
    <div className="grid gap-x-8 gap-y-6 md:grid-cols-[14rem_1fr]">
      <List
        title="Keys"
        entries={[
          ["/", "Go to the filter"],
          ["j k", "Next or previous row"],
          ["Enter", "Open the row"],
          ["?", "This help"],
          ...destinations
            .filter(({ admin }) => canView || !admin)
            .map(({ key, label }): [string, string] => [`g ${key}`, label]),
        ]}
        keys
      />
      <div className="space-y-6">
        <List title="Operators" entries={operators} />
        <List title="Properties" entries={properties.map(({ name, description }) => [name, description])} />
      </div>
    </div>
  );
}

function List({ title, entries, keys = false }: { title: string; entries: [string, string][]; keys?: boolean }) {
  return (
    <div>
      <h3 className="mb-2 border-b-2 border-foreground pb-1 font-bold">{title}</h3>
      <dl className="grid grid-cols-[auto_1fr] items-baseline gap-x-4 gap-y-1.5 text-sm">
        {entries.map(([term, meaning]) => (
          <div key={term} className="contents">
            <dt className={cn("flex gap-1 text-sm whitespace-nowrap", !keys && "font-mono")}>
              {keys ? term.split(" ").map((key) => <Kbd key={key}>{key}</Kbd>) : term}
            </dt>
            <dd className="text-muted-foreground">{meaning}</dd>
          </div>
        ))}
      </dl>
    </div>
  );
}

function moveRow(step: 1 | -1) {
  const rows = [...document.querySelectorAll<HTMLElement>("[data-row-target]")];
  const current = rows.findIndex((row) => row.closest("tr")?.contains(document.activeElement));
  const next = current === -1 ? rows[0] : rows[Math.min(rows.length - 1, Math.max(0, current + step))];
  next?.focus();
  next?.scrollIntoView({ block: "nearest" });
}
