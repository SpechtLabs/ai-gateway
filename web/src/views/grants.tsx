"use client";

import { GrantTable } from "@/components/grant-table";
import { Empty, PageHeader, Result } from "@/components/states";
import { useApi } from "@/lib/api/hooks";
import type { GrantList } from "@/lib/api/types.gen";
import { useNow } from "@/lib/use-now";

export function GrantsView() {
  const now = useNow();
  const grants = useApi<GrantList>("/api/v1/grants");
  return (
    <>
      <PageHeader title="Grants" />
      <Result from={grants}>
        {({ items }) =>
          items.length ? (
            <GrantTable grants={items} now={now} showUser onChange={grants.reload} />
          ) : (
            <Empty title="No grants">
              A grant gives one person extra money in one budget until its window ends. Admins add one on the person's
              page under Users.
            </Empty>
          )
        }
      </Result>
    </>
  );
}
