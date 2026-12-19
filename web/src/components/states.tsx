import type { ReactNode } from "react";
import { Button } from "@/components/ui/button";
import type { ApiError } from "@/lib/api/client";
import type { Loaded } from "@/lib/api/hooks";
import { cn } from "@/lib/utils";

export function Loading({ rows = 4, label = "Loading" }: { rows?: number; label?: string }) {
  return (
    <div role="status" className="appear-late space-y-2 py-2">
      <span className="sr-only">{label}</span>
      {Array.from({ length: rows }, (_, index) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: the rows are all the same.
        <div key={index} className="h-4 rounded-sm bg-wash" />
      ))}
    </div>
  );
}

export function ErrorNote({ error, retry }: { error: ApiError; retry?: () => void }) {
  return (
    <div role="alert" className="my-2 max-w-2xl border-l-2 border-critical-fill bg-critical-wash px-3 py-2">
      <p className="font-semibold">{error.message}</p>
      {error.advice.map((line) => (
        <p key={line}>{line}</p>
      ))}
      {retry && (
        <Button className="mt-2" onClick={retry}>
          Try again
        </Button>
      )}
    </div>
  );
}

export function Empty({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="max-w-xl py-6">
      <p className="font-semibold">{title}</p>
      {children && <p className="mt-1 text-ink-soft">{children}</p>}
    </div>
  );
}

/** Shows the data, or what is in the way of it. New data replaces old data in place. */
export function Result<T>({
  from,
  rows,
  children,
}: {
  from: Pick<Loaded<T>, "data" | "error" | "loading" | "reload">;
  rows?: number;
  children: (data: T) => ReactNode;
}) {
  const { data, error, loading, reload } = from;
  if (error && !loading) return <ErrorNote error={error} retry={reload} />;
  if (data === undefined) return <Loading rows={rows} />;
  return (
    <div className={cn("transition-opacity", loading && "opacity-50")} aria-busy={loading}>
      {children(data)}
    </div>
  );
}

export function PageHeader({ title, children }: { title: ReactNode; children?: ReactNode }) {
  return (
    <header className="mb-4 flex min-h-7 flex-wrap items-center gap-x-4 gap-y-2">
      <h1 className="text-title font-semibold">{title}</h1>
      {children}
    </header>
  );
}

export function Section({ title, aside, children }: { title: string; aside?: ReactNode; children: ReactNode }) {
  return (
    <section className="mt-8 first:mt-0 [header+&]:mt-0">
      <div className="mb-2 flex flex-wrap items-baseline justify-between gap-x-4">
        <h2 className="font-semibold">{title}</h2>
        {aside}
      </div>
      {children}
    </section>
  );
}
