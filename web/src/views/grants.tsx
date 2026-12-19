"use client";

import { HandCoins } from "lucide-react";
import { GrantTable } from "@/components/grant-table";
import { Empty, PageHeader, Panel, Result } from "@/components/states";
import { useApi } from "@/lib/api/hooks";
import type { GrantList } from "@/lib/api/types.gen";
import { useNow } from "@/lib/use-now";

export function GrantsView() {
  const now = useNow();
  const grants = useApi<GrantList>("/api/v1/grants");
  return (
    <>
      <PageHeader title="Grants" description="Extra money for one person in one budget, until its window ends." />
      <Result from={grants}>
        {({ items }) =>
          items.length ? (
            <Panel>
              <GrantTable grants={items} now={now} showUser onChange={grants.reload} />
            </Panel>
          ) : (
            <Empty icon={HandCoins} title="No grants">
              A grant gives one person extra money in one budget until its window ends. Admins add one on the person's
              page under Users.
            </Empty>
          )
        }
      </Result>
    </>
  );
}
