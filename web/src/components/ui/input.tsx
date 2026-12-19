import type { ComponentProps } from "react";
import { cn } from "@/lib/utils";

const field =
  "w-full rounded-md border border-line bg-raised px-2 hover:border-line-strong aria-invalid:border-critical-fill disabled:opacity-50";

function Input({ className, ...props }: ComponentProps<"input">) {
  return <input data-slot="input" className={cn(field, "h-7", className)} {...props} />;
}

function Textarea({ className, ...props }: ComponentProps<"textarea">) {
  return <textarea data-slot="textarea" className={cn(field, "min-h-16 py-1.5", className)} {...props} />;
}

function NativeSelect({ className, ...props }: ComponentProps<"select">) {
  return <select data-slot="native-select" className={cn(field, "h-7 w-auto pr-1", className)} {...props} />;
}

export { Input, NativeSelect, Textarea };
