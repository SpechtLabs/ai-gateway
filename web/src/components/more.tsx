import { ErrorNote } from "@/components/states";
import { Button } from "@/components/ui/button";
import type { Pages } from "@/lib/api/hooks";

/** The end of a list that loads page by page. */
export function More<T>({ pages }: { pages: Pages<T> }) {
  return (
    <div className="py-3">
      {pages.error && pages.items && <ErrorNote error={pages.error} />}
      {pages.more && (
        <Button onClick={pages.more} disabled={pages.loadingMore}>
          {pages.loadingMore ? "Loading" : "Show more"}
        </Button>
      )}
    </div>
  );
}
