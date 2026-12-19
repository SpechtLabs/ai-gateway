"use client";

import { type ReactNode, useState } from "react";
import { ErrorNote } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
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

  const submit = async (form: FormData) => {
    setBusy(true);
    setError(undefined);
    try {
      await run(form);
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
        className="relative"
        onClick={() => {
          setError(undefined);
          setOpen(true);
        }}
      >
        {trigger}
      </Button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent title={title}>
          <form
            className="space-y-3"
            onSubmit={(event) => {
              event.preventDefault();
              submit(new FormData(event.currentTarget));
            }}
          >
            {children}
            {error && <ErrorNote error={error} />}
            <Button type="submit" variant={danger ? "danger" : "primary"} disabled={busy}>
              {action}
            </Button>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
}

export function Field({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return (
    // biome-ignore lint/a11y/noLabelWithoutControl: the control is the child.
    <label className="block">
      <span className="mb-0.5 block">{label}</span>
      {children}
      {hint && <span className="mt-0.5 block text-small text-ink-soft">{hint}</span>}
    </label>
  );
}
