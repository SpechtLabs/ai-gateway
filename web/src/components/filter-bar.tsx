"use client";

import { X } from "lucide-react";
import { type KeyboardEvent, useEffect, useId, useMemo, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useApi } from "@/lib/api/hooks";
import type { ModelList } from "@/lib/api/types.gen";
import { complete, type Suggestion } from "@/lib/query/complete";
import { parseQuery } from "@/lib/query/grammar";
import { cn } from "@/lib/utils";

const clients = ["claude-code", "codex", "opencode"];

/** The input for the filter language. It reports a query when it is valid. */
export function FilterBar({
  value,
  onChange,
  placeholder = "model:opus cost:>1 status:error, or an ID",
}: {
  value: string;
  onChange: (query: string) => void;
  placeholder?: string;
}) {
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const [text, setText] = useState(value);
  const [caret, setCaret] = useState(value.length);
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(-1);
  const [tried, setTried] = useState(true);

  // The address can change without the input, through a link or the back button.
  useEffect(() => {
    setText(value);
    setTried(true);
  }, [value]);

  const models = useApi<ModelList>("/api/v1/models").data;
  const known = useMemo(() => ({ model: models?.items.map(({ name }) => name) ?? [], client: clients }), [models]);
  const completion = complete(text, caret, known, new Date());
  const items = open ? completion.items : [];
  const errors = parseQuery(text).errors;
  // Don't complain about the part that is still being typed.
  const shownErrors = errors.filter((error) => tried || caret < error.start || caret > error.end);

  const submit = (query: string) => {
    setOpen(false);
    setActive(-1);
    setTried(true);
    if (parseQuery(query).errors.length === 0) onChange(query.trim());
  };

  const choose = (item: Suggestion) => {
    const done = !item.insert.endsWith(":");
    const rest = text.slice(completion.to);
    const inserted = item.insert + (done && !rest.startsWith(" ") ? " " : "");
    const next = text.slice(0, completion.from) + inserted + rest;
    const position = completion.from + inserted.length;
    setText(next);
    setCaret(position);
    setActive(-1);
    setTried(false);
    if (done) submit(next);
    requestAnimationFrame(() => {
      input.current?.focus();
      input.current?.setSelectionRange(position, position);
    });
  };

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
    } else if (event.key === "Tab" && items[active]) {
      event.preventDefault();
      choose(items[active]);
    } else if (event.key === "Escape") {
      if (open && items.length) setOpen(false);
      else input.current?.blur();
    }
  };

  const syncCaret = () => setCaret(input.current?.selectionStart ?? text.length);

  return (
    <search className="relative min-w-0 flex-1 basis-80">
      <div className="relative">
        <Input
          ref={input}
          data-filter-input=""
          role="combobox"
          aria-label="Filter"
          aria-expanded={items.length > 0}
          aria-controls={`${id}-list`}
          aria-autocomplete="list"
          aria-activedescendant={items[active] ? `${id}-${active}` : undefined}
          aria-invalid={shownErrors.length > 0}
          aria-describedby={shownErrors.length ? `${id}-errors` : undefined}
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
          placeholder={placeholder}
          className="pr-8 font-mono"
          value={text}
          onChange={(event) => {
            setText(event.target.value);
            setCaret(event.target.selectionStart ?? event.target.value.length);
            setOpen(true);
            setActive(-1);
            setTried(false);
          }}
          onFocus={() => {
            setOpen(true);
            syncCaret();
          }}
          onSelect={syncCaret}
          onBlur={() => {
            setOpen(false);
            setTried(true);
          }}
          onKeyDown={onKeyDown}
        />
        {text && (
          <Button
            variant="ghost"
            className="absolute top-0 right-0 size-7 px-0"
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
      </div>

      <div
        id={`${id}-list`}
        role="listbox"
        aria-label="Suggestions"
        hidden={items.length === 0}
        className="absolute top-8 z-20 w-full max-w-md rounded-md border border-line bg-raised py-1 shadow-[0_8px_24px_rgb(0_0_0/0.18)]"
      >
        {items.map((item, index) => (
          // biome-ignore lint/a11y/useKeyWithClickEvents: the keys are handled by the input, which keeps the focus.
          <div
            key={item.label}
            id={`${id}-${index}`}
            role="option"
            tabIndex={-1}
            aria-selected={index === active}
            className={cn("flex cursor-pointer gap-3 px-2 py-0.5", index === active && "bg-wash")}
            onPointerMove={() => setActive(index)}
            // Keeps the focus in the input.
            onMouseDown={(event) => event.preventDefault()}
            onClick={() => choose(item)}
          >
            <span className="min-w-20 font-mono">{item.label}</span>
            <span className="truncate text-ink-soft">{item.detail}</span>
          </div>
        ))}
      </div>

      {shownErrors.length > 0 && (
        <div id={`${id}-errors`} role="alert" className="mt-1 text-critical">
          {shownErrors.map((error) => (
            <p key={error.start}>
              <code className="font-mono">{text.slice(error.start, error.end)}</code>: {error.message}
            </p>
          ))}
        </div>
      )}
    </search>
  );
}
