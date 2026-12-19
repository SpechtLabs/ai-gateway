import { CircleAlert, Inbox, type LucideIcon } from "lucide-react";
import type { ReactNode } from "react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { EmptyDescription, EmptyHeader, EmptyMedia, Empty as EmptyState, EmptyTitle } from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import type { ApiError } from "@/lib/api/client";
import type { Loaded } from "@/lib/api/hooks";
import { cn } from "@/lib/utils";

export function Loading({ rows = 4, label = "Loading" }: { rows?: number; label?: string }) {
  return (
    <div role="status" className="appear-late space-y-2 p-4">
      <span className="sr-only">{label}</span>
      {Array.from({ length: rows }, (_, index) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: the rows are all the same.
        <Skeleton key={index} className="h-6" />
      ))}
    </div>
  );
}

export function ErrorNote({ error, retry }: { error: ApiError; retry?: () => void }) {
  return (
    <Alert variant="destructive" className="max-w-2xl">
      <CircleAlert aria-hidden />
      <AlertTitle>{error.message}</AlertTitle>
      <AlertDescription>
        {error.advice.map((line) => (
          <p key={line}>{line}</p>
        ))}
        {retry && (
          <Button variant="outline" size="sm" className="mt-2 text-foreground" onClick={retry}>
            Try again
          </Button>
        )}
      </AlertDescription>
    </Alert>
  );
}

export function Empty({
  title,
  icon: Icon = Inbox,
  children,
}: {
  title: string;
  icon?: LucideIcon;
  children?: ReactNode;
}) {
  return (
    <EmptyState className="border py-10">
      <EmptyHeader>
        <EmptyMedia variant="icon">
          <Icon aria-hidden />
        </EmptyMedia>
        <EmptyTitle>{title}</EmptyTitle>
        {children && <EmptyDescription>{children}</EmptyDescription>}
      </EmptyHeader>
    </EmptyState>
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
    <div className={cn("flex flex-col gap-6 transition-opacity", loading && "opacity-50")} aria-busy={loading}>
      {children(data)}
    </div>
  );
}

/** The title of a page, what it is for, and what can be done on it. */
export function PageHeader({
  title,
  description,
  children,
}: {
  title: ReactNode;
  description?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <header className="flex flex-wrap items-end justify-between gap-x-6 gap-y-3">
      <div className="min-w-0">
        <h1 className="text-2xl font-semibold tracking-tight">{title}</h1>
        {description && <p className="mt-1 text-muted-foreground">{description}</p>}
      </div>
      {children && <div className="flex flex-wrap items-center gap-2">{children}</div>}
    </header>
  );
}

/** A card with a title. `flush` lets a table reach the edges. */
export function Section({
  title,
  description,
  aside,
  flush = false,
  className,
  children,
}: {
  title: ReactNode;
  description?: ReactNode;
  aside?: ReactNode;
  flush?: boolean;
  className?: string;
  children: ReactNode;
}) {
  return (
    <Card className={className}>
      <CardHeader className={cn(flush && "border-b")}>
        <CardTitle>
          <h2>{title}</h2>
        </CardTitle>
        {description && <CardDescription>{description}</CardDescription>}
        {aside && <CardAction>{aside}</CardAction>}
      </CardHeader>
      <CardContent className={cn(flush && "-mt-4 -mb-4 px-0")}>{children}</CardContent>
    </Card>
  );
}

/** Rows of filters and choices above a list. */
export function Toolbar({ children }: { children: ReactNode }) {
  return <div className="flex flex-wrap items-start gap-2">{children}</div>;
}

/** A list in a card, without a title. */
export function Panel({ children, className }: { children: ReactNode; className?: string }) {
  return <Card className={cn("gap-0 py-0", className)}>{children}</Card>;
}
