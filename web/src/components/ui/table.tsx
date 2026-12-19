import type { ComponentProps } from "react";
import { cn } from "@/lib/utils";

/** Scrolls sideways on its own when the window is too narrow. */
function Table({ className, ...props }: ComponentProps<"table">) {
  return (
    <div data-slot="table-container" className="relative w-full overflow-x-auto">
      <table data-slot="table" className={cn("w-full border-collapse tabular-nums", className)} {...props} />
    </div>
  );
}

function TableRow({ className, ...props }: ComponentProps<"tr">) {
  return (
    <tr
      data-slot="table-row"
      className={cn("relative border-b border-line focus-within:bg-wash hover:bg-wash", className)}
      {...props}
    />
  );
}

function TableHead({ className, numeric, ...props }: ComponentProps<"th"> & { numeric?: boolean }) {
  return (
    <th
      scope="col"
      data-slot="table-head"
      className={cn(
        "border-b border-line-strong py-1 pr-4 text-left font-normal whitespace-nowrap text-ink-soft last:pr-0",
        numeric && "text-right",
        className,
      )}
      {...props}
    />
  );
}

function TableCell({ className, numeric, ...props }: ComponentProps<"td"> & { numeric?: boolean }) {
  return (
    <td
      data-slot="table-cell"
      className={cn("py-[5px] pr-4 align-baseline last:pr-0", numeric && "text-right whitespace-nowrap", className)}
      {...props}
    />
  );
}

export { Table, TableCell, TableHead, TableRow };
