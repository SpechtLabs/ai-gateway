"use client";

import { Check, TriangleAlert } from "lucide-react";
import { useSyncExternalStore } from "react";

interface Note {
  id: number;
  text: string;
  tone: "good" | "critical";
}

const shownFor = 3_500;
let notes: Note[] = [];
let nextId = 1;
const listeners = new Set<() => void>();

function publish(next: Note[]) {
  notes = next;
  for (const listener of listeners) listener();
}

/** Confirms something the person just did. It goes away by itself. */
export function toast(text: string, tone: Note["tone"] = "good"): void {
  const id = nextId++;
  publish([...notes.slice(-2), { id, text, tone }]);
  setTimeout(() => publish(notes.filter((note) => note.id !== id)), shownFor);
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

const none: Note[] = [];

/** Shows the notes. Mount it once. Screen readers hear them without losing their place. */
export function Toaster() {
  const shown = useSyncExternalStore(
    subscribe,
    () => notes,
    () => none,
  );
  return (
    <div
      role="status"
      aria-live="polite"
      className="pointer-events-none fixed right-4 bottom-4 z-50 flex flex-col items-end gap-2"
    >
      {shown.map(({ id, text, tone }) => (
        <p
          key={id}
          className="pointer-events-auto flex animate-in items-center gap-2 rounded-sm bg-foreground px-3.5 py-2.5 font-semibold text-background fade-in"
        >
          {tone === "good" ? (
            <Check aria-hidden className="size-4" />
          ) : (
            <TriangleAlert aria-hidden className="size-4" />
          )}
          {text}
        </p>
      ))}
    </div>
  );
}
