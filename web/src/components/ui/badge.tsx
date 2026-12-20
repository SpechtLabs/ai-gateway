import { cva, type VariantProps } from "class-variance-authority";
import type * as React from "react";
import { cn } from "@/lib/utils";

// A state is a word with an icon in the state's color, without a pill around
// it. `tag` is the exception: a plain frame for names such as groups.
const badgeVariants = cva(
  "inline-flex w-fit shrink-0 items-center gap-1 text-sm font-semibold whitespace-nowrap [&>svg]:pointer-events-none [&>svg]:size-3.5 [&>svg]:shrink-0",
  {
    variants: {
      variant: {
        quiet: "font-normal text-muted-foreground",
        good: "text-good",
        warning: "text-warning",
        critical: "text-critical",
        tag: "rounded-sm border px-1.5 text-[0.8125rem] font-normal",
      },
    },
    defaultVariants: {
      variant: "quiet",
    },
  },
);

function Badge({
  className,
  variant = "quiet",
  ...props
}: React.ComponentProps<"span"> & VariantProps<typeof badgeVariants>) {
  return <span data-slot="badge" className={cn(badgeVariants({ variant }), className)} {...props} />;
}

export { Badge, badgeVariants };
