"use client";

import { ChevronRight } from "lucide-react";
import { useState } from "react";
import { WhyRefused } from "@/components/decision";
import { More } from "@/components/more";
import { useMe } from "@/components/session-context";
import { Empty, Result } from "@/components/states";
import { Moment, UserName } from "@/components/values";
import { withParams } from "@/lib/api/client";
import { usePages } from "@/lib/api/hooks";
import type { RefusedRequest, RefusedRequestList } from "@/lib/api/types.gen";
import { count } from "@/lib/format";
import type { Range } from "@/lib/url-state";
import { cn } from "@/lib/utils";

/**
 * The requests the gateway refused before they started. They ran nowhere and
 * cost nothing, so they are in no other list. The gateway writes down the
 * first six of a person in a minute and counts the rest.
 */
export function Refusals({ everyone, now, range }: { everyone: boolean; now: number; range: Range }) {
  const me = useMe();
  const { from, to, days } = range;
  const pages = usePages<RefusedRequestList>(
    // Without a name a viewer would get everybody's, so "mine" waits until the gateway said who is asking.
    everyone || me.data
      ? withParams("/api/v1/refusals", { from, to, user: everyone ? undefined : me.data?.user })
      : null,
    ({ nextPage }) => (nextPage ? { page: nextPage } : undefined),
  );
  const notListed = (pages.first as RefusedRequestList | undefined)?.notListed ?? 0;

  return (
    <Result from={{ ...pages, data: pages.items, error: pages.items ? undefined : pages.error }} rows={8}>
      {(items) =>
        items.length ? (
          <div>
            <p className="mb-4 max-w-3xl text-lg">
              <RefusalsSentence
                shown={items.length}
                more={Boolean(pages.more)}
                notListed={notListed}
                everyone={everyone}
                days={days}
              />
            </p>
            <ul className="border-t-2 border-foreground">
              {items.map((item) => (
                <Row key={item.requestId} item={item} now={now} showUser={everyone} />
              ))}
            </ul>
            <More pages={pages} />
          </div>
        ) : (
          <Empty title={everyone ? "The gateway refused nobody" : "The gateway refused none of your requests"}>
            {days === 1 ? "Today" : `In the last ${days} days`} every request got as far as a provider. A request is
            refused before that when a budget is used up, a model isn't allowed, or the account is blocked. Choose a
            longer time to look further back.
          </Empty>
        )
      }
    </Result>
  );
}

/** How many are here, and how many the gateway only counted. */
export function RefusalsSentence({
  shown,
  more,
  notListed,
  everyone,
  days,
}: {
  shown: number;
  more: boolean;
  notListed: number;
  everyone: boolean;
  days: number;
}) {
  return (
    <>
      {days === 1 ? "Today" : `In the last ${days} days`} the gateway refused {more ? "more than " : ""}
      {shown === 1 ? "1 request" : `${count(shown)} requests`}
      {everyone ? "" : " of yours"} before {shown === 1 && !more ? "it" : "they"} started.
      {notListed > 0 &&
        ` ${count(notListed)} more came so fast after another that the gateway only counted ${notListed === 1 ? "it" : "them"}.`}{" "}
      None of them reached a provider, and none was billed.
    </>
  );
}

function Row({ item, now, showUser }: { item: RefusedRequest; now: number; showUser: boolean }) {
  const [open, setOpen] = useState(false);
  return (
    <li className="border-b">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="grid w-full grid-cols-[1rem_minmax(0,1fr)] items-baseline gap-x-2 py-2.5 text-left hover:bg-muted sm:grid-cols-[1rem_8rem_minmax(0,1fr)]"
      >
        <ChevronRight aria-hidden className={cn("size-4 self-center transition-transform", open && "rotate-90")} />
        <span className="font-bold tabular-nums max-sm:col-start-2">
          <Moment time={item.at} now={now} />
        </span>
        <span className="min-w-0 max-sm:col-start-2">
          <span className="text-pretty">{item.reason.sentence}</span>
          <span className="block text-sm text-muted-foreground">
            {showUser && (
              <>
                <UserName id={item.user} name={item.userName} />,{" "}
              </>
            )}
            {item.requestedModel ? `asked for ${item.requestedModel}` : "no model named"}, answered with status{" "}
            {item.status}
            {item.more ? `, and ${count(item.more)} more in the same minute that were only counted` : ""}
          </span>
        </span>
      </button>
      {open && (
        <div className="pb-4 sm:pl-6">
          <WhyRefused item={item} />
        </div>
      )}
    </li>
  );
}
