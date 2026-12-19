"use client";

import { cn } from "@/lib/utils";

/** A choice between a few values that are all visible. */
export function Segmented<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: T;
  options: readonly { value: T; label: string }[];
  onChange: (value: T) => void;
}) {
  return (
    <fieldset className="inline-flex h-8 items-center rounded-lg bg-muted p-[3px] text-muted-foreground">
      <legend className="sr-only">{label}</legend>
      {options.map((option) => (
        <button
          key={option.value}
          type="button"
          aria-pressed={option.value === value}
          onClick={() => onChange(option.value)}
          className={cn(
            "h-full rounded-md border border-transparent px-2.5 text-sm font-medium whitespace-nowrap text-foreground/60 transition-colors outline-none hover:text-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50",
            option.value === value && "bg-background text-foreground shadow-xs dark:border-input dark:bg-input/30",
          )}
        >
          {option.label}
        </button>
      ))}
    </fieldset>
  );
}
