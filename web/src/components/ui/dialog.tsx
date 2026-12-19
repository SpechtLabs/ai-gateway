"use client";

import { Dialog as DialogPrimitive } from "@base-ui/react/dialog";
import { X } from "lucide-react";
import { type ReactNode, useRef } from "react";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

function Dialog(props: DialogPrimitive.Root.Props) {
  return <DialogPrimitive.Root data-slot="dialog" {...props} />;
}

function DialogContent({ title, className, children }: { title: string; className?: string; children: ReactNode }) {
  const popup = useRef<HTMLDivElement>(null);
  // Start in the form instead of on the close button.
  const firstField = () => popup.current?.querySelector<HTMLElement>("input, select, textarea") ?? true;

  return (
    <DialogPrimitive.Portal>
      <DialogPrimitive.Backdrop className="fixed inset-0 z-40 bg-[#000]/35 transition-opacity duration-100 data-ending-style:opacity-0 data-starting-style:opacity-0" />
      <DialogPrimitive.Popup
        ref={popup}
        initialFocus={firstField}
        data-slot="dialog-content"
        className={cn(
          "fixed top-[12vh] left-1/2 z-50 flex max-h-[80vh] w-[calc(100%-2rem)] max-w-md -translate-x-1/2 flex-col rounded-lg border border-line bg-raised shadow-[0_12px_32px_rgb(0_0_0/0.25)] transition-opacity duration-100 data-ending-style:opacity-0 data-starting-style:opacity-0",
          className,
        )}
      >
        <div className="flex items-center justify-between border-b border-line py-2 pr-2 pl-4">
          <DialogPrimitive.Title className="font-semibold">{title}</DialogPrimitive.Title>
          <DialogPrimitive.Close render={<Button variant="ghost" size="icon" aria-label="Close" />}>
            <X aria-hidden />
          </DialogPrimitive.Close>
        </div>
        <div className="overflow-y-auto p-4">{children}</div>
      </DialogPrimitive.Popup>
    </DialogPrimitive.Portal>
  );
}

export { Dialog, DialogContent };
