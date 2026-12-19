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
    <fieldset className="inline-flex rounded-md border border-line bg-raised p-px">
      <legend className="sr-only">{label}</legend>
      {options.map((option) => (
        <button
          key={option.value}
          type="button"
          aria-pressed={option.value === value}
          onClick={() => onChange(option.value)}
          className={cn(
            "h-6 rounded-sm px-2 whitespace-nowrap text-ink-soft hover:text-ink",
            option.value === value && "bg-ink font-semibold text-surface hover:text-surface",
          )}
        >
          {option.label}
        </button>
      ))}
    </fieldset>
  );
}
