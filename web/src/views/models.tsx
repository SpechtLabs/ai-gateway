"use client";

import { Globe, Search } from "lucide-react";
import Link from "next/link";
import { CopyButton } from "@/components/copy";
import { ModelStatus } from "@/components/model-status";
import { Segmented } from "@/components/segmented";
import { Empty, PageHeader, Result, Toolbar } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { LineDisc } from "@/components/values";
import { useApi } from "@/lib/api/hooks";
import type { Model, ModelList } from "@/lib/api/types.gen";
import { compact } from "@/lib/format";
import { byVendor, matches, rate } from "@/lib/models";
import { modelHref } from "@/lib/navigation";
import { useUrlState } from "@/lib/url-state";
import { useNow } from "@/lib/use-now";

const refresh = 30_000;

const shows = [
  { value: "all", label: "All models" },
  { value: "mine", label: "Ones I can use" },
] as const;

export function ModelsView() {
  const now = useNow();
  const [text, setText] = useUrlState("q");
  const [show, setShow] = useUrlState("show", "all");
  const models = useApi<ModelList>("/api/v1/models?all=true", refresh);

  return (
    <>
      <PageHeader
        title="Models"
        description="Every model the gateway offers, what it costs, and whether it answers right now. Open one to see how to use it."
      />
      <Toolbar>
        <div className="relative min-w-56 flex-1 sm:max-w-sm">
          <Search aria-hidden className="pointer-events-none absolute top-2.5 left-3 size-4" />
          <Input
            type="search"
            aria-label="Find a model"
            placeholder="Find by name or maker"
            className="pl-9"
            value={text}
            onChange={(event) => setText(event.target.value)}
          />
        </div>
        <Segmented
          label="Which models to show"
          value={show === "mine" ? "mine" : "all"}
          options={shows}
          onChange={setShow}
        />
      </Toolbar>
      <Result from={models} rows={10}>
        {({ items }) => {
          const found = items.filter((model) => matches(model, text) && (show !== "mine" || model.allowed));
          if (!items.length) {
            return (
              <Empty title="The gateway offers no models yet">
                An operator adds them under models in the gateway's configuration.
              </Empty>
            );
          }
          if (!found.length) {
            return (
              <Empty
                title={text ? `No model matches "${text}"` : "You can't use any model yet"}
                action={
                  <Button
                    variant="outline"
                    onClick={() => {
                      setText("");
                      setShow("all");
                    }}
                  >
                    Show all models
                  </Button>
                }
              >
                {text ? "Try a shorter name." : "Open a model to see which group you would need to be in."}
              </Empty>
            );
          }
          return (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Model</TableHead>
                  <TableHead
                    numeric
                    className="w-32 max-md:hidden"
                    title="How much text it can take in at once, in tokens"
                  >
                    Reads up to
                  </TableHead>
                  <TableHead numeric className="w-32 max-sm:hidden" title="US dollars for a million tokens it reads">
                    Input, per 1M
                  </TableHead>
                  <TableHead numeric className="w-32 max-sm:hidden" title="US dollars for a million tokens it writes">
                    Output, per 1M
                  </TableHead>
                  <TableHead className="pl-4 sm:w-56 sm:pl-8">Right now</TableHead>
                </TableRow>
              </TableHeader>
              {byVendor(found).map(({ vendor, models: list }) => (
                <TableBody key={vendor}>
                  <tr>
                    <th scope="colgroup" colSpan={5} className="pt-7 pb-1 text-left text-lg font-bold">
                      {vendor}
                    </th>
                  </tr>
                  {list.map((model) =>
                    model.aliasOf ? (
                      <AliasRow
                        key={model.name}
                        model={model}
                        behind={items.find(({ name }) => name === model.aliasOf)}
                      />
                    ) : (
                      <ModelRow key={model.name} model={model} now={now} />
                    ),
                  )}
                </TableBody>
              ))}
            </Table>
          );
        }}
      </Result>
    </>
  );
}

/**
 * An alias that is listed on its own. Price, size and route are those of the
 * model behind it, so the row only says which one that is.
 */
function AliasRow({ model, behind }: { model: Model; behind?: Model }) {
  return (
    <TableRow>
      <TableCell colSpan={5} className="whitespace-normal">
        <div className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3">
          <LineDisc model={model.aliasOf ?? model.name} className="size-3 translate-y-px" />
          <p className="flex flex-wrap items-center gap-x-2">
            <code className="font-mono text-sm font-bold">{model.name}</code>
            <CopyButton text={model.name} what="the model ID" />
            <span className="text-muted-foreground">
              another name for{" "}
              <Link href={modelHref(model.aliasOf ?? model.name)} className="link text-foreground">
                {behind?.displayName || model.aliasOf}
              </Link>
            </span>
          </p>
        </div>
      </TableCell>
    </TableRow>
  );
}

function ModelRow({ model, now }: { model: Model; now: number }) {
  return (
    <TableRow>
      <TableCell className="w-full max-w-0 whitespace-normal">
        <div className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3">
          <LineDisc model={model.name} className="size-3 translate-y-px" />
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <Link
                href={modelHref(model.name)}
                className="text-base font-bold after:absolute after:inset-0 focus-visible:underline max-sm:whitespace-nowrap sm:truncate"
              >
                {model.displayName || model.name}
              </Link>
              {model.webSearch && (
                <span title="Can search the web">
                  <Globe aria-label="Can search the web" className="size-4 text-muted-foreground" />
                </span>
              )}
              <span className="flex min-w-0 items-center text-muted-foreground max-sm:hidden">
                <code className="truncate font-mono text-sm">{model.name}</code>
                <CopyButton text={model.name} what="the model ID" className="relative z-10" />
              </span>
            </div>
            {model.description && <p className="truncate text-muted-foreground max-lg:hidden">{model.description}</p>}
          </div>
        </div>
      </TableCell>
      <TableCell numeric className="max-md:hidden">
        {model.contextWindow ? `${compact(model.contextWindow)} tokens` : <Unknown model={model} />}
      </TableCell>
      <TableCell numeric className="max-sm:hidden">
        {model.price ? model.price.free ? "Free" : rate(model.price.input) : <Unknown model={model} />}
      </TableCell>
      <TableCell numeric className="max-sm:hidden">
        {model.price ? model.price.free ? "Free" : rate(model.price.output) : <Unknown model={model} />}
      </TableCell>
      <TableCell className="pl-4 whitespace-nowrap sm:pl-8">
        <ModelStatus model={model} now={now} />
      </TableCell>
    </TableRow>
  );
}

/** A router has no size or price of its own: they are those of the model it picks. */
function Unknown({ model }: { model: Model }) {
  return <span className="text-muted-foreground">{model.auto ? "as picked" : "not stated"}</span>;
}
