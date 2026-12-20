import { ChevronDown } from "lucide-react";
import type * as React from "react";
import { fieldClass } from "@/components/ui/input";
import { cn } from "@/lib/utils";

function NativeSelect({ className, ...props }: React.ComponentProps<"select">) {
  return (
    <div className={cn("relative w-fit has-[select:disabled]:opacity-45", className)} data-slot="native-select-wrapper">
      <select data-slot="native-select" className={cn(fieldClass, "h-9 appearance-none pr-9")} {...props} />
      <ChevronDown aria-hidden className="pointer-events-none absolute top-1/2 right-3 size-4 -translate-y-1/2" />
    </div>
  );
}

export { NativeSelect };
