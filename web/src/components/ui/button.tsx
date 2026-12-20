import { Button as ButtonPrimitive } from "@base-ui/react/button";
import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "@/lib/utils";

// A button is a small sign plate: black for the one thing a dialog or a page
// is there for, an outline for the rest.
const buttonVariants = cva(
  "inline-flex shrink-0 items-center justify-center rounded-sm border border-transparent font-semibold whitespace-nowrap select-none disabled:pointer-events-none disabled:opacity-45 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
  {
    variants: {
      variant: {
        default: "bg-primary text-primary-foreground hover:bg-primary/85",
        outline: "border-foreground bg-background hover:bg-muted aria-expanded:bg-muted",
        secondary: "bg-muted text-foreground hover:bg-border",
        ghost: "hover:bg-muted aria-expanded:bg-muted",
        destructive: "border-critical text-critical hover:bg-critical-wash",
        danger: "bg-critical-fill text-white hover:bg-critical-fill/85",
      },
      size: {
        default: "h-9 gap-2 px-3.5 text-sm",
        sm: "h-8 gap-1.5 px-3 text-sm",
        xs: "h-7 gap-1 px-2 text-[0.8125rem]",
        icon: "size-9",
        "icon-sm": "size-8",
        "icon-xs": "size-7",
      },
    },
    defaultVariants: {
      variant: "default",
      size: "default",
    },
  },
);

function Button({
  className,
  variant = "default",
  size = "default",
  ...props
}: ButtonPrimitive.Props & VariantProps<typeof buttonVariants>) {
  return <ButtonPrimitive data-slot="button" className={cn(buttonVariants({ variant, size, className }))} {...props} />;
}

export { Button, buttonVariants };
