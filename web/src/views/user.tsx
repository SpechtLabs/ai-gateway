"use client";

import { Ban } from "lucide-react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { ActionDialog, Field } from "@/components/action-dialog";
import { Budgets } from "@/components/budgets";
import { CopyButton } from "@/components/copy";
import { GrantTable } from "@/components/grant-table";
import { useMe } from "@/components/session-context";
import { RangePicker, SpendOverTime } from "@/components/spend";
import { Empty, PageHeader, Result, Section } from "@/components/states";
import { SpendSentence } from "@/components/summary";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { NativeSelect } from "@/components/ui/native-select";
import { Textarea } from "@/components/ui/textarea";
import { UsageTable } from "@/components/usage-table";
import { ModelName, Moment } from "@/components/values";
import { ApiError, mutate, withParams } from "@/lib/api/client";
import { useApi } from "@/lib/api/hooks";
import type { Budget, BudgetList, GrantList, UsageSummary, User } from "@/lib/api/types.gen";
import { both, equals, since } from "@/lib/filter/language";
import { count } from "@/lib/format";
import { backgroundClass, modelLine } from "@/lib/model-lines";
import { dollarsToMicros } from "@/lib/money";
import { searchHref, sessionsHref } from "@/lib/navigation";
import { rangeOf, useUrlState } from "@/lib/url-state";
import { sumBy } from "@/lib/usage";
import { useNow } from "@/lib/use-now";

export function UserView() {
  const id = useSearchParams().get("id");
  if (!id) {
    return (
      <Empty title="This link names no person">
        Open one from the <Link href="/admin/users">list of people</Link>.
      </Empty>
    );
  }
  return <Detail key={id} id={id} />;
}

function Detail({ id }: { id: string }) {
  const now = useNow();
  const { isAdmin } = useMe();
  const [rangeValue, setRange] = useUrlState("range", "30");
  const range = rangeOf(rangeValue, now);
  const userPath = `/api/v1/users/${encodeURIComponent(id)}`;

  const account = useApi<User>(userPath);
  const budgets = useApi<BudgetList>(`${userPath}/budgets`);
  const grants = useApi<GrantList>("/api/v1/grants");
  const usage = useApi<UsageSummary>(
    withParams("/api/v1/usage/summary", { user: id, groupBy: "day,model", from: range.from, to: range.to }),
  );
  const user = account.data;
  const own = grants.data?.items.filter((grant) => grant.user === id) ?? [];
  const limited = budgets.data?.items.filter((budget) => !budget.unlimited) ?? [];

  return (
    <>
      <PageHeader
        back={{ href: "/admin/users", label: "People" }}
        title={user?.name || "A person without a name"}
        description={
          <>
            Signs in as <code className="font-mono text-sm break-all text-foreground">{id}</code>
            <CopyButton text={id} what="the ID" className="align-middle" />
          </>
        }
      >
        <Button variant="outline" nativeButton={false} render={<Link href={sessionsHref(equals("user", id), "all")} />}>
          Their sessions
        </Button>
        <Button variant="outline" nativeButton={false} render={<Link href={searchHref(equals("user", id), "all")} />}>
          Their requests
        </Button>
        {isAdmin && user && (
          <div className="flex gap-2">
            {limited.length > 0 && (
              <GrantDialog
                user={id}
                budgets={limited}
                onDone={() => {
                  budgets.reload();
                  grants.reload();
                }}
              />
            )}
            <BlockDialog user={user} path={`${userPath}/block`} onDone={account.reload} />
          </div>
        )}
      </PageHeader>

      <Result from={account} rows={3}>
        {(found) => <About user={found} now={now} />}
      </Result>

      <Result from={budgets} rows={3}>
        {({ items }) =>
          items.length ? (
            <Section title="Budgets">
              <Budgets budgets={items} now={now} />
            </Section>
          ) : (
            <Section title="Budgets">
              <Empty title="No budget applies to this person">Their requests aren't limited by cost.</Empty>
            </Section>
          )
        }
      </Result>
      {grants.data && own.length > 0 && (
        <Section title="Grants" description="Extra money on top of a budget, until that budget starts again.">
          <GrantTable
            grants={own}
            now={now}
            onChange={() => {
              grants.reload();
              budgets.reload();
            }}
          />
        </Section>
      )}

      <Result from={usage} rows={8}>
        {(summary) =>
          summary.items.length ? (
            <>
              <SpendOverTime title="What they spent" summary={summary}>
                <div className="flex flex-wrap items-start justify-between gap-x-8 gap-y-3">
                  <SpendSentence rows={summary.items} days={range.days} who={user?.name || "this person"} />
                  <RangePicker value={rangeValue} onChange={setRange} />
                </div>
              </SpendOverTime>
              <Section title="By model" description="Open a row to see the requests behind it.">
                <UsageTable
                  label="Model"
                  totals={sumBy(summary.items, (row) => row.key.model)}
                  name={({ key }) => <ModelName model={key} />}
                  href={({ key }) =>
                    searchHref(both(equals("user", id), equals("model", key), since(range.from.slice(0, 10))), "all")
                  }
                  barClass={({ key }) => backgroundClass[modelLine(key).slot]}
                />
              </Section>
            </>
          ) : (
            <Section title="What they spent" aside={<RangePicker value={rangeValue} onChange={setRange} />}>
              <Empty title="Nothing in this time">Choose a longer time.</Empty>
            </Section>
          )
        }
      </Result>
    </>
  );
}

function About({ user, now }: { user: User; now: number }) {
  return (
    <>
      {user.blocked && (
        <div className="grid max-w-3xl grid-cols-[auto_minmax(0,1fr)] gap-x-3 rounded-sm bg-critical-wash p-4">
          <Ban aria-hidden className="mt-0.5 size-5 text-critical" />
          <div>
            <p className="font-bold">Blocked: the gateway refuses every request of this person</p>
            <p>The reason given: {user.blockReason || "none"}</p>
          </div>
        </div>
      )}
      <dl className="grid max-w-3xl grid-cols-[9rem_minmax(0,1fr)] gap-x-4 gap-y-1">
        <dt className="text-muted-foreground">Groups</dt>
        <dd>{user.groups.join(", ") || "none"}</dd>
        <dt className="text-muted-foreground">First seen</dt>
        <dd>
          <Moment time={user.firstSeen} now={now} />
        </dd>
        <dt className="text-muted-foreground">Last seen</dt>
        <dd>
          <Moment time={user.lastSeen} now={now} />
        </dd>
        <dt className="text-muted-foreground">Estimated costs</dt>
        <dd>
          {user.estimatedRequests === 0
            ? "None in the last 7 days"
            : `${count(user.estimatedRequests)} requests in the last 7 days were cut off before the provider counted them, so their cost is an estimate.`}
        </dd>
      </dl>
    </>
  );
}

function BlockDialog({ user, path, onDone }: { user: User; path: string; onDone: () => void }) {
  const name = user.name || user.id;
  if (user.blocked) {
    return (
      <ActionDialog
        key="unblock"
        trigger="Unblock"
        title={`Unblock ${name}`}
        action="Unblock"
        run={() => mutate("DELETE", path)}
        onDone={onDone}
      >
        <p>Their next request goes through again.</p>
      </ActionDialog>
    );
  }
  return (
    <ActionDialog
      key="block"
      trigger="Block"
      title={`Block ${name}`}
      action="Block"
      danger
      run={(form) => mutate("POST", path, { reason: String(form.get("reason")).trim() })}
      onDone={onDone}
    >
      <p>Their next request is refused, even with a valid token. Requests that are running finish.</p>
      <Field label="Why" hint="Goes into the audit log and is shown on this page.">
        <Textarea name="reason" required />
      </Field>
    </ActionDialog>
  );
}

function GrantDialog({ user, budgets, onDone }: { user: string; budgets: Budget[]; onDone: () => void }) {
  return (
    <ActionDialog
      trigger="Give a grant"
      title="Give a grant"
      action="Give the grant"
      run={async (form) => {
        const amountMicros = dollarsToMicros(String(form.get("amount")));
        if (!amountMicros) throw new ApiError(0, "The amount isn't valid.", ["Enter dollars, such as 50 or 12.50."]);
        await mutate("POST", "/api/v1/grants", {
          user,
          budget: form.get("budget"),
          amountMicros,
          reason: String(form.get("reason")).trim(),
        });
      }}
      onDone={onDone}
    >
      <p>Extra money on top of the limit. It ends when the budget starts again.</p>
      <Field label="Budget">
        <NativeSelect name="budget" className="w-full">
          {budgets.map((budget) => (
            <option key={budget.name}>{budget.name}</option>
          ))}
        </NativeSelect>
      </Field>
      <Field label="Dollars">
        <Input name="amount" inputMode="decimal" autoComplete="off" required placeholder="50" />
      </Field>
      <Field label="Why" hint="Goes into the audit log.">
        <Textarea name="reason" required />
      </Field>
    </ActionDialog>
  );
}
