"use client";

import type * as React from "react";
import { cn } from "@/lib/utils";

// Tables sit on the page without a frame. The head ends in a heavy rule, and
// the highlight of a row reaches a little past the text on both sides.
function Table({ className, ...props }: React.ComponentProps<"table">) {
  return (
    <div data-slot="table-container" className="relative -mx-3 overflow-x-auto px-3">
      <table data-slot="table" className={cn("w-full caption-bottom text-sm", className)} {...props} />
    </div>
  );
}

function TableHeader({ className, ...props }: React.ComponentProps<"thead">) {
  return (
    <thead
      data-slot="table-header"
      className={cn("[&_tr]:border-b-2 [&_tr]:border-foreground", className)}
      {...props}
    />
  );
}

function TableBody({ className, ...props }: React.ComponentProps<"tbody">) {
  return <tbody data-slot="table-body" className={className} {...props} />;
}

const bleed =
  "before:pointer-events-none before:absolute before:inset-y-0 before:-right-3 before:-left-3 before:-z-10 before:bg-transparent";

function TableRow({ className, ...props }: React.ComponentProps<"tr">) {
  return (
    <tr
      data-slot="table-row"
      className={cn(
        "relative isolate border-b",
        bleed,
        "focus-within:before:bg-muted hover:before:bg-muted has-aria-expanded:before:bg-muted",
        className,
      )}
      {...props}
    />
  );
}

function TableHead({ className, numeric, ...props }: React.ComponentProps<"th"> & { numeric?: boolean }) {
  return (
    <th
      scope="col"
      data-slot="table-head"
      className={cn(
        "h-9 px-3 text-left align-bottom text-[0.8125rem] leading-tight font-semibold whitespace-nowrap first:pl-0 last:pr-0 [&:not(:empty)]:pb-2",
        numeric && "text-right",
        className,
      )}
      {...props}
    />
  );
}

function TableCell({ className, numeric, ...props }: React.ComponentProps<"td"> & { numeric?: boolean }) {
  return (
    <td
      data-slot="table-cell"
      className={cn(
        "px-3 py-2.5 align-middle first:pl-0 last:pr-0",
        numeric && "text-right whitespace-nowrap tabular-nums",
        className,
      )}
      {...props}
    />
  );
}

export { Table, TableBody, TableCell, TableHead, TableHeader, TableRow };
