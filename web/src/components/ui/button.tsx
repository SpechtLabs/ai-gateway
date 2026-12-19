import { Button as ButtonPrimitive } from "@base-ui/react/button";
import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "@/lib/utils";

const buttonVariants = cva(
  "inline-flex shrink-0 items-center justify-center gap-1.5 rounded-md border whitespace-nowrap select-none disabled:opacity-50 [&_svg]:size-3.5 [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        primary: "border-ink bg-ink font-semibold text-surface hover:bg-ink-fill",
        outline: "border-line bg-raised hover:border-line-strong",
        ghost: "border-transparent text-ink-soft hover:bg-wash hover:text-ink",
        danger: "border-critical-fill bg-critical-fill font-semibold text-[#fff] hover:brightness-90",
      },
      size: { default: "h-7 px-2.5", icon: "size-7" },
    },
    defaultVariants: { variant: "outline", size: "default" },
  },
);

function Button({
  className,
  variant,
  size,
  ...props
}: Omit<ButtonPrimitive.Props, "className"> & { className?: string } & VariantProps<typeof buttonVariants>) {
  return <ButtonPrimitive data-slot="button" className={cn(buttonVariants({ variant, size }), className)} {...props} />;
}

export { Button, buttonVariants };
