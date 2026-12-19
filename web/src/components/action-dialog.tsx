"use client";

import { type ReactNode, useRef, useState } from "react";
import { ErrorNote } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { ApiError } from "@/lib/api/client";

/** A button that opens a form. It stays open with the error when the change fails. */
export function ActionDialog({
  trigger,
  title,
  action,
  danger = false,
  children,
  run,
  onDone,
}: {
  trigger: string;
  title: string;
  /** The label of the button that makes the change. */
  action: string;
  danger?: boolean;
  children: ReactNode;
  run: (form: FormData) => Promise<unknown>;
  onDone: () => void;
}) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<ApiError>();
  const form = useRef<HTMLFormElement>(null);
  // Start in the form instead of on the close button.
  const firstField = () => form.current?.querySelector<HTMLElement>("input, select, textarea") ?? true;

  const submit = async (data: FormData) => {
    setBusy(true);
    setError(undefined);
    try {
      await run(data);
      setOpen(false);
      onDone();
    } catch (cause) {
      setError(cause instanceof ApiError ? cause : new ApiError(0, "The change failed.", ["Try again."]));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <Button
        variant={danger ? "destructive" : "outline"}
        size="sm"
        className="relative"
        onClick={() => {
          setError(undefined);
          setOpen(true);
        }}
      >
        {trigger}
      </Button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent initialFocus={firstField} className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{title}</DialogTitle>
          </DialogHeader>
          <form
            ref={form}
            className="grid gap-4"
            onSubmit={(event) => {
              event.preventDefault();
              submit(new FormData(event.currentTarget));
            }}
          >
            <div className="space-y-3 text-muted-foreground [&_label]:text-foreground">{children}</div>
            {error && <ErrorNote error={error} />}
            <DialogFooter>
              <DialogClose render={<Button type="button" variant="outline" />}>Cancel</DialogClose>
              <Button type="submit" variant={danger ? "destructive" : "default"} disabled={busy}>
                {action}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
}

export function Field({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return (
    // biome-ignore lint/a11y/noLabelWithoutControl: the control is the child.
    <label className="grid gap-1.5">
      <span className="font-medium">{label}</span>
      {children}
      {hint && <span className="text-xs text-muted-foreground">{hint}</span>}
    </label>
  );
}
