"use client";

import { cn } from "@/lib/utils";

/** A choice between a few values that are all visible. The chosen one is the black plate. */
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
    <fieldset className="inline-flex h-9 max-w-full overflow-x-auto rounded-sm border border-foreground">
      <legend className="sr-only">{label}</legend>
      {options.map((option) => (
        <button
          key={option.value}
          type="button"
          aria-pressed={option.value === value}
          onClick={() => onChange(option.value)}
          className={cn(
            "h-full border-l border-foreground px-3 text-sm max-sm:px-2 font-semibold whitespace-nowrap first:rounded-l-[2px] first:border-l-0 last:rounded-r-[2px] focus-visible:relative focus-visible:z-10",
            option.value === value ? "bg-foreground text-background" : "hover:bg-muted",
          )}
        >
          {option.label}
        </button>
      ))}
    </fieldset>
  );
}
