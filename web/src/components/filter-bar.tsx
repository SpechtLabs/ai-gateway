"use client";

import { CircleHelp, Search, X } from "lucide-react";
import { type KeyboardEvent, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import { openShortcuts } from "@/components/shortcuts";
import { Button } from "@/components/ui/button";
import { Kbd } from "@/components/ui/kbd";
import type { ApiError } from "@/lib/api/client";
import { useApi } from "@/lib/api/hooks";
import type { FilterPropertyList, ModelList } from "@/lib/api/types.gen";
import { complete, type Suggestion } from "@/lib/filter/complete";
import { cn } from "@/lib/utils";

const clients = ["claude-code", "codex", "opencode"];
const endpoints = ["/v1/messages", "/v1/responses", "/v1/chat/completions"];

/** The server says what is wrong with a filter. This picks that answer out. */
export function filterProblem(error?: ApiError): ApiError | undefined {
  return error?.status === 400 ? error : undefined;
}

/**
 * The input for filters. It completes them, and the server checks them: a
 * filter the server refuses comes back as `problem`.
 */
export function FilterBar({
  value,
  onChange,
  problem,
  placeholder = 'model contains "opus" && cost > 1',
}: {
  value: string;
  onChange: (filter: string) => void;
  problem?: ApiError;
  placeholder?: string;
}) {
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const placeCaret = useRef<number>(undefined);
  const [text, setText] = useState(value);
  const [caret, setCaret] = useState(value.length);
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(-1);

  // The address can change without the input, through a link or the back button.
  useEffect(() => setText(value), [value]);

  const properties = useApi<FilterPropertyList>("/api/v1/filter/properties").data?.items;
  const models = useApi<ModelList>("/api/v1/models").data;
  const known = useMemo(() => {
    const names = models?.items.map(({ name }) => name) ?? [];
    return { model: names, requested_model: names, client: clients, endpoint: endpoints };
  }, [models]);
  const completion = complete(text, caret, properties ?? [], known);
  const items = open ? completion.items : [];
  const pending = text.trim() !== value.trim();
  const shownProblem = pending ? undefined : problem;

  const submit = (filter: string) => {
    setOpen(false);
    setActive(-1);
    onChange(filter.trim());
  };

  const choose = (item: Suggestion) => {
    const next = text.slice(0, completion.from) + item.insert + text.slice(completion.to).trimStart();
    const position = completion.from + item.insert.length;
    setText(next);
    setCaret(position);
    setActive(-1);
    setOpen(true);
    if (item.done) onChange(next.trim());
    placeCaret.current = position;
  };

  // The caret moves behind what was inserted, right when the new text is in
  // the input. Later would be too late: whoever types on quickly would write
  // into the middle of the filter.
  // biome-ignore lint/correctness/useExhaustiveDependencies: the text is what puts the insertion on screen.
  useLayoutEffect(() => {
    const position = placeCaret.current;
    if (position === undefined) return;
    placeCaret.current = undefined;
    input.current?.focus();
    input.current?.setSelectionRange(position, position);
  }, [text]);

  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      setOpen(true);
      const length = completion.items.length;
      if (length)
        setActive((current) => (current + (event.key === "ArrowDown" ? 1 : current < 0 ? 0 : -1) + length) % length);
    } else if (event.key === "Enter") {
      event.preventDefault();
      if (items[active]) choose(items[active]);
      else submit(text);
    } else if (event.key === "Tab" && items.length > 0 && text.slice(completion.from, caret)) {
      event.preventDefault();
      choose(items[Math.max(0, active)]);
    } else if (event.key === "Escape") {
      if (open && items.length) setOpen(false);
      else input.current?.blur();
    }
  };

  const syncCaret = () => setCaret(input.current?.selectionStart ?? text.length);

  return (
    <search className="relative min-w-0 flex-1 basis-96">
      <div
        className={cn(
          "flex h-9 items-center gap-2 rounded-sm border border-input bg-background pr-1 pl-3 focus-within:border-foreground focus-within:outline-3 focus-within:outline-offset-1 focus-within:outline-signal hover:border-foreground",
          shownProblem && "border-critical",
        )}
      >
        <Search aria-hidden className="size-4 shrink-0" />
        <input
          ref={input}
          data-filter-input=""
          role="combobox"
          aria-label="Filter"
          aria-expanded={items.length > 0}
          aria-controls={`${id}-list`}
          aria-autocomplete="list"
          aria-activedescendant={items[active] ? `${id}-${active}` : undefined}
          aria-invalid={shownProblem !== undefined}
          aria-describedby={shownProblem ? `${id}-problem` : undefined}
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
          placeholder={placeholder}
          className="h-full min-w-0 flex-1 bg-transparent font-mono text-sm outline-none placeholder:text-muted-foreground"
          value={text}
          onChange={(event) => {
            setText(event.target.value);
            setCaret(event.target.selectionStart ?? event.target.value.length);
            setOpen(true);
            setActive(-1);
          }}
          onFocus={() => {
            setOpen(true);
            syncCaret();
          }}
          onSelect={syncCaret}
          onBlur={() => setOpen(false)}
          onKeyDown={onKeyDown}
        />
        {pending && (
          <span className="flex shrink-0 items-center gap-1.5 text-sm text-muted-foreground max-sm:hidden">
            <Kbd>Enter</Kbd> to search
          </span>
        )}
        {text && (
          <Button
            variant="ghost"
            size="icon-xs"
            aria-label="Clear the filter"
            onClick={() => {
              setText("");
              submit("");
              input.current?.focus();
            }}
          >
            <X aria-hidden />
          </Button>
        )}
        <Button
          variant="ghost"
          size="icon-xs"
          aria-label="How filters work"
          title="How filters work"
          onClick={openShortcuts}
        >
          <CircleHelp aria-hidden />
        </Button>
      </div>

      <div
        id={`${id}-list`}
        role="listbox"
        aria-label={completion.title}
        hidden={items.length === 0}
        className="absolute top-10 z-40 max-h-80 w-full max-w-xl overflow-y-auto rounded-sm border border-foreground bg-popover p-1 text-sm text-popover-foreground shadow-[0_8px_24px_rgb(0_0_0/0.18)]"
      >
        <p aria-hidden className="px-2 py-1 text-[0.8125rem] text-muted-foreground">
          {completion.title}
        </p>
        {items.map((item, index) => (
          // biome-ignore lint/a11y/useKeyWithClickEvents: the keys are handled by the input, which keeps the focus.
          <div
            key={item.label}
            id={`${id}-${index}`}
            role="option"
            tabIndex={-1}
            aria-selected={index === active}
            className={cn(
              "group flex cursor-pointer items-center gap-3 rounded-xs px-2 py-1.5",
              index === active && "bg-foreground text-background",
            )}
            onPointerMove={() => setActive(index)}
            // Keeps the focus in the input.
            onMouseDown={(event) => event.preventDefault()}
            onClick={() => choose(item)}
          >
            <span className="min-w-28 font-mono">{item.label}</span>
            <span className={cn("min-w-0 flex-1 truncate", index !== active && "text-muted-foreground")}>
              {item.detail}
            </span>
            {item.tag && <span className={cn(index !== active && "text-muted-foreground")}>{item.tag}</span>}
          </div>
        ))}
      </div>

      {shownProblem && (
        <div id={`${id}-problem`} role="alert" className="mt-2 text-critical">
          <p className="font-bold">{shownProblem.message}</p>
          {shownProblem.advice.map((line) => (
            <p key={line}>{line}</p>
          ))}
        </div>
      )}
    </search>
  );
}
