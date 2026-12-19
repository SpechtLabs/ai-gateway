"use client";

import { Boxes, Globe, Search } from "lucide-react";
import Link from "next/link";
import { CopyButton } from "@/components/copy";
import { ModelStatus } from "@/components/model-status";
import { Segmented } from "@/components/segmented";
import { Empty, PageHeader, Panel, Result, Toolbar } from "@/components/states";
import { Input } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ModelSwatch } from "@/components/values";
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
        description="Every model the gateway offers, what it costs, and whether you can use it right now."
      />
      <Toolbar>
        <div className="relative min-w-56 flex-1 sm:max-w-sm">
          <Search aria-hidden className="pointer-events-none absolute top-2 left-2.5 size-4 text-muted-foreground" />
          <Input
            type="search"
            aria-label="Find a model"
            placeholder="Find by name, maker or alias"
            className="bg-card pl-8"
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
              <Empty icon={Boxes} title="No models are configured">
                An operator adds them under models in the gateway's configuration.
              </Empty>
            );
          }
          if (!found.length) {
            return (
              <Empty icon={Search} title="No model matches">
                Try a shorter name, or show all models.
              </Empty>
            );
          }
          return (
            <Panel>
              <Table>
                <TableHeader>
                  <TableRow className="hover:bg-transparent">
                    <TableHead>Model</TableHead>
                    <TableHead numeric className="w-28 max-md:hidden">
                      Context
                    </TableHead>
                    <TableHead numeric className="w-28 max-sm:hidden" title="US dollars per million tokens">
                      Input / 1M
                    </TableHead>
                    <TableHead numeric className="w-28 max-sm:hidden" title="US dollars per million tokens">
                      Output / 1M
                    </TableHead>
                    <TableHead className="w-40 pl-6">Status</TableHead>
                  </TableRow>
                </TableHeader>
                {byVendor(found).map(({ vendor, models: list }) => (
                  <TableBody key={vendor}>
                    <TableRow className="bg-muted/50 hover:bg-muted/50">
                      <TableHead scope="colgroup" colSpan={5} className="h-8 font-display text-foreground">
                        {vendor}{" "}
                        <span className="font-sans font-normal text-muted-foreground">
                          {list.length === 1 ? "1 model" : `${list.length} models`}
                        </span>
                      </TableHead>
                    </TableRow>
                    {list.map((model) => (
                      <ModelRow key={model.name} model={model} now={now} />
                    ))}
                  </TableBody>
                ))}
              </Table>
            </Panel>
          );
        }}
      </Result>
    </>
  );
}

function ModelRow({ model, now }: { model: Model; now: number }) {
  return (
    <TableRow className="relative">
      <TableCell className="w-full max-w-0 py-2.5 whitespace-normal">
        <div className="flex items-center gap-2">
          <ModelSwatch model={model.name} />
          <Link
            href={modelHref(model.name)}
            className="truncate font-medium outline-none after:absolute after:inset-0 focus-visible:underline"
          >
            {model.displayName || model.name}
          </Link>
          {model.webSearch && (
            <span title="Can search the web" className="text-muted-foreground">
              <Globe aria-label="Can search the web" className="size-3.5" />
            </span>
          )}
        </div>
        <div className="flex items-center gap-1 pl-[1.125rem] text-muted-foreground">
          <code className="truncate font-mono text-xs">{model.name}</code>
          <CopyButton text={model.name} what="the model ID" className="relative z-10 size-6" />
        </div>
        {model.description && (
          <p className="truncate pl-[1.125rem] text-muted-foreground max-lg:hidden">{model.description}</p>
        )}
      </TableCell>
      <TableCell numeric className="max-md:hidden">
        {model.contextWindow ? compact(model.contextWindow) : <Dash />}
      </TableCell>
      <TableCell numeric className="max-sm:hidden">
        {model.price ? model.price.free ? "Free" : rate(model.price.input) : <Dash />}
      </TableCell>
      <TableCell numeric className="max-sm:hidden">
        {model.price ? model.price.free ? "Free" : rate(model.price.output) : <Dash />}
      </TableCell>
      <TableCell className="pl-6">
        <ModelStatus model={model} now={now} />
      </TableCell>
    </TableRow>
  );
}

function Dash() {
  return <span className="text-muted-foreground">n/a</span>;
}
