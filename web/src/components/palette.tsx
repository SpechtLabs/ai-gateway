"use client";

import { Boxes, CornerDownLeft, type LucideIcon, Moon, Search, Sun } from "lucide-react";
import { useRouter } from "next/navigation";
import { useEffect, useMemo, useRef, useState } from "react";
import { useMe } from "@/components/session-context";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { useApi } from "@/lib/api/hooks";
import type { ModelList } from "@/lib/api/types.gen";
import { both } from "@/lib/filter/language";
import { destinations, modelHref, searchHref } from "@/lib/navigation";
import { applyTheme } from "@/lib/theme";
import { cn } from "@/lib/utils";

const openEvent = "aigw:palette";

/** Opens the palette from anywhere. */
export function openPalette() {
  document.dispatchEvent(new Event(openEvent));
}

interface Entry {
  id: string;
  group: "Go to" | "Models" | "Do";
  label: string;
  hint?: string;
  icon: LucideIcon;
  words: string;
  run: () => void;
}

/** Words of the query must all appear, in any order. */
export function rank(entries: Entry[], query: string): Entry[] {
  const wanted = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (!wanted.length) return entries;
  return entries
    .filter(({ words }) => wanted.every((word) => words.includes(word)))
    .sort(
      (left, right) =>
        Number(right.label.toLowerCase().startsWith(wanted[0])) -
        Number(left.label.toLowerCase().startsWith(wanted[0])),
    );
}

/** One box to get anywhere: pages, models, and a few actions. Ctrl or Command with K opens it. */
export function Palette() {
  const router = useRouter();
  const { canView } = useMe();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [index, setIndex] = useState(0);
  const list = useRef<HTMLDivElement>(null);
  // Only asked for once somebody opens the palette.
  const models = useApi<ModelList>(open ? "/api/v1/models?all=true" : null);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && !event.altKey && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setOpen((value) => !value);
      }
    };
    const onOpen = () => setOpen(true);
    document.addEventListener("keydown", onKeyDown);
    document.addEventListener(openEvent, onOpen);
    return () => {
      document.removeEventListener("keydown", onKeyDown);
      document.removeEventListener(openEvent, onOpen);
    };
  }, []);

  const entries = useMemo<Entry[]>(() => {
    const go = (href: string) => () => router.push(href);
    const pages: Entry[] = destinations
      .filter(({ admin }) => canView || !admin)
      .map(({ href, label, about, icon }) => ({
        id: `page-${href}`,
        group: "Go to",
        label,
        hint: about,
        icon,
        words: `${label} ${about}`.toLowerCase(),
        run: go(href),
      }));
    const found: Entry[] = (models.data?.items ?? []).map((model) => ({
      id: `model-${model.name}`,
      group: "Models",
      label: model.displayName || model.name,
      hint: model.name,
      icon: Boxes,
      words:
        `${model.displayName} ${model.name} ${model.vendor ?? ""} ${(model.aliases ?? []).join(" ")}`.toLowerCase(),
      run: go(modelHref(model.name)),
    }));
    const actions: Entry[] = [
      {
        id: "theme-dark",
        group: "Do",
        label: "Use the dark theme",
        icon: Moon,
        words: "theme dark night",
        run: () => applyTheme("dark"),
      },
      {
        id: "theme-light",
        group: "Do",
        label: "Use the light theme",
        icon: Sun,
        words: "theme light day",
        run: () => applyTheme("light"),
      },
    ];
    return [...pages, ...found, ...actions];
  }, [canView, models.data, router]);

  const text = query.trim();
  const shown = useMemo(() => {
    const ranked = rank(entries, query);
    if (!text) return ranked;
    // Whatever was typed can always be looked for in the requests.
    const search: Entry = {
      id: "search",
      group: "Do",
      label: `Find requests with “${text}”`,
      icon: Search,
      words: "",
      run: () => router.push(searchHref(both(JSON.stringify(text)))),
    };
    return [...ranked, search];
  }, [entries, query, text, router]);

  const current = Math.min(index, Math.max(0, shown.length - 1));
  const choose = (entry?: Entry) => {
    if (!entry) return;
    setOpen(false);
    entry.run();
  };

  useEffect(() => {
    list.current?.querySelector(`[data-index="${current}"]`)?.scrollIntoView({ block: "nearest" });
  }, [current]);

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (next) {
          setQuery("");
          setIndex(0);
        }
      }}
    >
      <DialogContent showCloseButton={false} className="top-[18%] translate-y-0 gap-0 overflow-hidden p-0 sm:max-w-xl">
        <DialogTitle className="sr-only">Jump to a page, a model or an action</DialogTitle>
        <DialogDescription className="sr-only">
          Type to narrow the list, use the arrow keys, and press Enter.
        </DialogDescription>
        <div className="flex items-center gap-2 border-b px-3">
          <Search aria-hidden className="size-4 shrink-0 text-muted-foreground" />
          <input
            role="combobox"
            aria-expanded
            aria-controls="palette-list"
            aria-activedescendant={shown[current] ? `palette-${shown[current].id}` : undefined}
            aria-label="Jump to"
            placeholder="Jump to a page or a model"
            className="h-11 w-full bg-transparent outline-none placeholder:text-muted-foreground"
            value={query}
            onChange={(event) => {
              setQuery(event.target.value);
              setIndex(0);
            }}
            onKeyDown={(event) => {
              if (event.key === "ArrowDown" || event.key === "ArrowUp") {
                event.preventDefault();
                const step = event.key === "ArrowDown" ? 1 : -1;
                setIndex((current + step + shown.length) % Math.max(1, shown.length));
              } else if (event.key === "Enter") {
                event.preventDefault();
                choose(shown[current]);
              }
            }}
          />
        </div>
        <div
          ref={list}
          id="palette-list"
          role="listbox"
          aria-label="Results"
          className="max-h-80 overflow-y-auto p-1.5"
        >
          {shown.length === 0 && <p className="px-2 py-6 text-center text-muted-foreground">Nothing matches.</p>}
          {shown.map((entry, position) => (
            <div key={entry.id}>
              {(position === 0 || shown[position - 1].group !== entry.group) && (
                <p className="px-2 pt-2 pb-1 text-xs text-muted-foreground">{entry.group}</p>
              )}
              {/* biome-ignore lint/a11y/useKeyWithClickEvents: the keys are handled by the input, which keeps the focus. */}
              <div
                id={`palette-${entry.id}`}
                role="option"
                tabIndex={-1}
                aria-selected={position === current}
                data-index={position}
                className={cn(
                  "flex cursor-pointer items-center gap-2.5 rounded-md px-2 py-1.5",
                  position === current && "bg-accent text-accent-foreground",
                )}
                onPointerMove={() => setIndex(position)}
                onClick={() => choose(entry)}
              >
                <entry.icon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
                <span className="truncate">{entry.label}</span>
                {entry.hint && (
                  <span className="ml-auto truncate pl-4 text-xs text-muted-foreground">{entry.hint}</span>
                )}
                {position === current && (
                  <CornerDownLeft
                    aria-hidden
                    className={cn("size-3.5 shrink-0 text-muted-foreground", !entry.hint && "ml-auto")}
                  />
                )}
              </div>
            </div>
          ))}
        </div>
      </DialogContent>
    </Dialog>
  );
}
