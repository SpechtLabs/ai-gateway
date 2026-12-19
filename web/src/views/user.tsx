"use client";

import { Ban } from "lucide-react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { ActionDialog, Field } from "@/components/action-dialog";
import { Budgets } from "@/components/budgets";
import { GrantTable } from "@/components/grant-table";
import { Fact, Facts } from "@/components/request-table";
import { useMe } from "@/components/session-context";
import { RangePicker, SpendOverTime } from "@/components/spend";
import { Empty, PageHeader, Result, Section } from "@/components/states";
import { UsageStats } from "@/components/stats";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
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
      <Empty title="The link names no user">
        Open one from the <Link href="/admin/users">list of users</Link>.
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
      <PageHeader title={user?.name || "User"} description={<span className="font-mono break-all">{id}</span>}>
        <Button
          variant="outline"
          size="sm"
          nativeButton={false}
          render={<Link href={sessionsHref(equals("user", id), "all")} />}
        >
          Sessions
        </Button>
        <Button
          variant="outline"
          size="sm"
          nativeButton={false}
          render={<Link href={searchHref(equals("user", id), "all")} />}
        >
          Requests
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
          items.length ? <Budgets budgets={items} now={now} /> : <Empty title="No budget applies to this user" />
        }
      </Result>
      {grants.data && own.length > 0 && (
        <Section title="Grants" description="Extra money on top of a budget, until its window ends." flush>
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

      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-lg font-semibold tracking-tight">Usage</h2>
        <RangePicker value={rangeValue} onChange={setRange} />
      </div>
      <Result from={usage} rows={8}>
        {(summary) =>
          summary.items.length ? (
            <>
              <UsageStats rows={summary.items} days={range.days} />
              <SpendOverTime summary={summary} />
              <Section title="By model" description="Open a row to see its requests." flush>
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
            <Empty title="Nothing used in this time">Choose a longer range.</Empty>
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
        <Alert variant="destructive">
          <Ban aria-hidden />
          <AlertTitle>Blocked</AlertTitle>
          <AlertDescription>{user.blockReason}</AlertDescription>
        </Alert>
      )}
      <Card size="sm">
        <CardContent>
          <Facts>
            <Fact name="Groups">{user.groups.join(", ") || "none"}</Fact>
            <Fact name="Seen">
              first <Moment time={user.firstSeen} now={now} />, last <Moment time={user.lastSeen} now={now} />
            </Fact>
            <Fact name="Estimated">
              {count(user.estimatedRequests)} requests in 7 days
              {user.estimatedRequests > 0 && ". Their cost is an estimate, because the client hung up early."}
            </Fact>
          </Facts>
        </CardContent>
      </Card>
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
      <Field label="Reason" hint="Goes into the audit log and is shown on this page.">
        <Textarea name="reason" required />
      </Field>
    </ActionDialog>
  );
}

function GrantDialog({ user, budgets, onDone }: { user: string; budgets: Budget[]; onDone: () => void }) {
  return (
    <ActionDialog
      trigger="Add a grant"
      title="Add a grant"
      action="Add the grant"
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
      <p>Extra money on top of the limit, until the budget's window ends.</p>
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
      <Field label="Reason" hint="Goes into the audit log.">
        <Textarea name="reason" required />
      </Field>
    </ActionDialog>
  );
}
