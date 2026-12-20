"use client";

import Link from "next/link";
import { GrantTable } from "@/components/grant-table";
import { Empty, PageHeader, Result } from "@/components/states";
import { buttonVariants } from "@/components/ui/button";
import { useApi } from "@/lib/api/hooks";
import type { GrantList } from "@/lib/api/types.gen";
import { useNow } from "@/lib/use-now";

export function GrantsView() {
  const now = useNow();
  const grants = useApi<GrantList>("/api/v1/grants");
  return (
    <>
      <PageHeader
        title="Grants"
        description="A grant is extra money for one person in one budget. It ends when that budget starts again."
      />
      <Result from={grants}>
        {({ items }) =>
          items.length ? (
            <GrantTable grants={items} now={now} showUser onChange={grants.reload} />
          ) : (
            <Empty
              title="Nobody has a grant right now"
              action={
                <Link href="/admin/users" className={buttonVariants({ variant: "outline" })}>
                  Choose a person
                </Link>
              }
            >
              An admin gives one on the person's page.
            </Empty>
          )
        }
      </Result>
    </>
  );
}
