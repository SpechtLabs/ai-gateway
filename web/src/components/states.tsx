import { CircleAlert } from "lucide-react";
import Link from "next/link";
import type { ReactNode } from "react";
import { Button } from "@/components/ui/button";
import type { ApiError } from "@/lib/api/client";
import type { Loaded } from "@/lib/api/hooks";
import { cn } from "@/lib/utils";

const widths = ["w-full", "w-11/12", "w-4/5", "w-full", "w-3/4"];

export function Loading({ rows = 4, label = "Loading" }: { rows?: number; label?: string }) {
  return (
    <div role="status" className="appear-late space-y-3 py-2">
      <span className="sr-only">{label}</span>
      {Array.from({ length: rows }, (_, index) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: the rows are all the same.
        <div key={index} className={cn("h-4 rounded-xs bg-muted", widths[index % widths.length])} />
      ))}
    </div>
  );
}

/** Something went wrong: what, and what to do about it. */
export function ErrorNote({ error, retry }: { error: ApiError; retry?: () => void }) {
  return (
    <div role="alert" className="grid max-w-2xl grid-cols-[auto_minmax(0,1fr)] gap-x-3 rounded-sm bg-critical-wash p-4">
      <CircleAlert aria-hidden className="mt-0.5 size-5 text-critical" />
      <div>
        <p className="font-bold">{error.message}</p>
        {error.advice.map((line) => (
          <p key={line}>{line}</p>
        ))}
        {retry && (
          <Button variant="outline" size="sm" className="mt-3" onClick={retry}>
            Try again
          </Button>
        )}
      </div>
    </div>
  );
}

/** Nothing to show, and what would change that. */
export function Empty({ title, children, action }: { title: string; children?: ReactNode; action?: ReactNode }) {
  return (
    <div className="max-w-2xl py-6 [&_p_a]:underline [&_p_a]:underline-offset-4">
      <p className="text-xl font-bold">{title}</p>
      {children && <p className="mt-1 text-muted-foreground">{children}</p>}
      {action && <div className="mt-4">{action}</div>}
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
    <div className={cn("flex flex-col gap-10 transition-opacity", loading && "opacity-50")} aria-busy={loading}>
      {children(data)}
    </div>
  );
}

/**
 * The top of a page: where it belongs, its name, and what can be done on it.
 * `lead` is the sentence that answers the page's question.
 */
export function PageHeader({
  title,
  description,
  lead,
  back,
  children,
}: {
  title: ReactNode;
  description?: ReactNode;
  lead?: ReactNode;
  /** The list this page is a detail of. */
  back?: { href: string; label: string };
  children?: ReactNode;
}) {
  return (
    <header className="flex flex-wrap items-end justify-between gap-x-8 gap-y-4">
      <div className="min-w-0 max-w-4xl">
        {back && (
          <p className="mb-2 text-muted-foreground">
            <Link href={back.href} className="link text-foreground">
              {back.label}
            </Link>
            <span aria-hidden className="mx-2">
              /
            </span>
          </p>
        )}
        <h1 className="text-[2rem] leading-[1.1] font-extrabold tracking-[-0.015em] sm:text-[2.5rem]">{title}</h1>
        {lead && <p className="mt-3 text-xl leading-snug font-semibold text-pretty">{lead}</p>}
        {description && <p className="mt-2 max-w-prose text-pretty text-muted-foreground">{description}</p>}
      </div>
      {children && <div className="flex flex-wrap items-center gap-2">{children}</div>}
    </header>
  );
}

/** A part of a page. It starts with a heavy rule and a heading, and has no box. */
export function Section({
  title,
  description,
  aside,
  className,
  children,
}: {
  title: ReactNode;
  description?: ReactNode;
  aside?: ReactNode;
  className?: string;
  children: ReactNode;
}) {
  return (
    <section className={cn("min-w-0 border-t-2 border-foreground pt-3", className)}>
      <div className="mb-4 flex flex-wrap items-start justify-between gap-x-8 gap-y-2">
        <div className="min-w-0">
          <h2 className="text-xl leading-tight font-bold">{title}</h2>
          {description && <p className="mt-1 max-w-prose text-pretty text-muted-foreground">{description}</p>}
        </div>
        {aside && <div className="flex flex-wrap items-center gap-2">{aside}</div>}
      </div>
      {children}
    </section>
  );
}

/** Rows of filters and choices above a list. */
export function Toolbar({ children }: { children: ReactNode }) {
  return <div className="flex flex-wrap items-start gap-x-3 gap-y-2">{children}</div>;
}

/** A sentence with figures in it. The figures are what the eye should find. */
export function Figure({ children }: { children: ReactNode }) {
  return <strong className="font-bold whitespace-nowrap tabular-nums">{children}</strong>;
}
