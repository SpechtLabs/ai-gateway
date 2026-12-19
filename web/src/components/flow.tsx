"use client";

import { useState } from "react";
import type { UsageSummaryRow } from "@/lib/api/types.gen";
import { type FlowLink, layoutFlow } from "@/lib/flow";
import { money, percent } from "@/lib/format";
import { fillClass, modelLine } from "@/lib/model-lines";
import { useWidth } from "@/lib/use-width";
import { cn } from "@/lib/utils";

const titles = ["Program", "Model", "Provider"];
const height = 320;
const bar = 8;
const labelRoom = 150;

/** Where the money went: from the programs people use, through the models, to the providers. */
export function Flow({ rows }: { rows: UsageSummaryRow[] }) {
  const [frame, width] = useWidth();
  const [active, setActive] = useState<FlowLink>();
  const flow = layoutFlow(rows, ["client", "model", "upstream"]);
  const narrow = width < 560;
  const room = narrow ? 96 : labelRoom;
  // The outer columns keep their names outside, the middle one beside its bar.
  const x = (column: number) => room + (column * (width - 2 * room - bar)) / 2;
  const y = (share: number) => 24 + share * (height - 24);

  return (
    <div ref={frame} className="min-w-0">
      {width > 0 && flow.total > 0 && (
        <svg
          role="img"
          aria-label="Spend from programs through models to providers"
          width={width}
          height={height}
          className="block overflow-visible text-xs"
        >
          {titles.map((title, column) => (
            <text
              key={title}
              x={column === 0 ? 0 : column === 1 ? x(1) + bar / 2 : width}
              y={10}
              textAnchor={column === 0 ? "start" : column === 1 ? "middle" : "end"}
              className="fill-muted-foreground"
            >
              {title}
            </text>
          ))}
          {flow.links.map((link) => {
            const x1 = x(link.from.column) + bar;
            const x2 = x(link.to.column);
            const middle = (x1 + x2) / 2;
            const [top1, bottom1] = [y(link.fromTop), y(link.fromTop + link.fromHeight)];
            const [top2, bottom2] = [y(link.toTop), y(link.toTop + link.toHeight)];
            const dimmed = active && active !== link && active.from !== link.to && active.to !== link.from;
            return (
              <path
                key={`${link.from.column}-${link.from.name}-${link.to.name}`}
                d={`M${x1},${top1} C${middle},${top1} ${middle},${top2} ${x2},${top2} L${x2},${bottom2} C${middle},${bottom2} ${middle},${bottom1} ${x1},${bottom1} Z`}
                className={cn(
                  "transition-opacity",
                  fillClass[modelLine(link.model).slot],
                  dimmed ? "opacity-10" : active === link ? "opacity-80" : "opacity-40",
                )}
                onPointerEnter={() => setActive(link)}
                onPointerLeave={() => setActive(undefined)}
              >
                <title>{`${link.from.name} to ${link.to.name}: ${money(link.value)}, ${percent(link.value / flow.total)}`}</title>
              </path>
            );
          })}
          {flow.columns.flat().map((node) => {
            const left = x(node.column);
            const middle = y(node.top + node.height / 2);
            const outside = node.column === 0 ? left - 8 : left + bar + 8;
            const tall = (height - 24) * node.height >= 11;
            return (
              <g key={`${node.column}-${node.name}`}>
                <rect
                  x={left}
                  y={y(node.top)}
                  width={bar}
                  height={Math.max(1, (height - 24) * node.height)}
                  rx={2}
                  className="fill-foreground/80"
                />
                {tall && (
                  <text
                    x={outside}
                    y={middle}
                    dominantBaseline="middle"
                    textAnchor={node.column === 0 ? "end" : "start"}
                    className="fill-foreground"
                  >
                    {clip(node.name, narrow ? 12 : 20)}
                    {node.column !== 1 && !narrow && (
                      <tspan className="fill-muted-foreground"> {percent(node.value / flow.total)}</tspan>
                    )}
                  </text>
                )}
              </g>
            );
          })}
        </svg>
      )}
      <p aria-live="polite" className="mt-2 min-h-5 text-muted-foreground tabular-nums">
        {active
          ? `${active.from.name} to ${active.to.name}: ${money(active.value)}, ${percent(active.value / flow.total)} of the spend`
          : "Point at a band to see what it carries. Its color is the model's line."}
      </p>
    </div>
  );
}

function clip(text: string, length: number): string {
  return text.length > length ? `${text.slice(0, length - 1)}…` : text;
}
