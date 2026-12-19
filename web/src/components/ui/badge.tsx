import { cva, type VariantProps } from "class-variance-authority";
import type { ComponentProps } from "react";
import { cn } from "@/lib/utils";

const badgeVariants = cva(
  "inline-flex items-baseline gap-1 rounded-sm px-1.5 text-small whitespace-nowrap [&_svg]:size-3 [&_svg]:self-center [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        neutral: "bg-wash text-ink-soft",
        warning: "bg-warning-wash text-warning",
        critical: "bg-critical-wash text-critical",
      },
    },
    defaultVariants: { variant: "neutral" },
  },
);

function Badge({ className, variant, ...props }: ComponentProps<"span"> & VariantProps<typeof badgeVariants>) {
  return <span data-slot="badge" className={cn(badgeVariants({ variant }), className)} {...props} />;
}

export { Badge };
