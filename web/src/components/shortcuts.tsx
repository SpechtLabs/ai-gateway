"use client";

import { useRouter } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import { useMe } from "@/components/session-context";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { destinations } from "@/lib/navigation";
import { fieldHelp } from "@/lib/query/complete";
import { fields } from "@/lib/query/grammar";

const chordMillis = 1_200;

/** Marks the element of a table row that j and k move to. */
export const rowTarget = { "data-row-target": "" };

export function Shortcuts() {
  const router = useRouter();
  const { canView } = useMe();
  const [open, setOpen] = useState(false);
  const chordUntil = useRef(0);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.metaKey || event.ctrlKey || event.altKey || event.defaultPrevented) return;
      const target = event.target as HTMLElement;
      if (target.closest("input, textarea, select, [role=dialog], [contenteditable]")) return;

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
        else router.push("/search");
      } else if (event.key === "j" || event.key === "k") {
        moveRow(event.key === "j" ? 1 : -1);
      }
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [router, canView]);

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent title="Keys and filters" className="max-w-2xl">
        <div className="grid gap-x-8 gap-y-4 sm:grid-cols-2">
          <List
            title="Keys"
            entries={[
              ["/", "Go to the filter"],
              ["j k", "Next or previous row"],
              ["Enter", "Open the row"],
              ...destinations
                .filter(({ admin }) => canView || !admin)
                .map(({ key, label }): [string, string] => [`g ${key}`, label]),
            ]}
          />
          <div>
            <List title="Filters" entries={fields.map((field) => [`${field}:`, fieldHelp[field]])} />
            <p className="mt-3 text-ink-soft">
              Filters add up. A comma means or: <code className="font-mono">model:opus,sonnet</code>. Put values with
              spaces in quotes. Anything else looks for a session or request ID.
            </p>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function List({ title, entries }: { title: string; entries: [string, string][] }) {
  return (
    <div>
      <h3 className="mb-1 font-semibold">{title}</h3>
      <dl className="grid grid-cols-[5rem_1fr] gap-y-0.5">
        {entries.map(([term, meaning]) => (
          <div key={term} className="contents">
            <dt className="font-mono">{term}</dt>
            <dd className="text-ink-soft">{meaning}</dd>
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
