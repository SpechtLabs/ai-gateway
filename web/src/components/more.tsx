import { ErrorNote } from "@/components/states";
import { Button } from "@/components/ui/button";
import type { Pages } from "@/lib/api/hooks";

/** The end of a list that loads page by page. */
export function More<T>({ pages }: { pages: Pages<T> }) {
  if (!pages.more && !(pages.error && pages.items)) return null;
  return (
    <div className="flex flex-col items-center gap-2 border-t p-3">
      {pages.error && pages.items && <ErrorNote error={pages.error} />}
      {pages.more && (
        <Button variant="outline" size="sm" onClick={pages.more} disabled={pages.loadingMore}>
          {pages.loadingMore ? "Loading" : "Show more"}
        </Button>
      )}
    </div>
  );
}
