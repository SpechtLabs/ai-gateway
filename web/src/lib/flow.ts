import type { UsageSummaryRow } from "@/lib/api/types.gen";

export interface FlowNode {
  column: number;
  name: string;
  value: number;
  /** Top and height as shares of the diagram's height. */
  top: number;
  height: number;
}

export interface FlowLink {
  from: FlowNode;
  to: FlowNode;
  value: number;
  /** Where the band leaves and arrives, as shares of the height. */
  fromTop: number;
  toTop: number;
  fromHeight: number;
  toHeight: number;
  /** The model the money went to, which colors the band. */
  model: string;
}

export interface Flow {
  columns: FlowNode[][];
  links: FlowLink[];
  total: number;
}

const other = "others";

/**
 * Lays out where the money went: program, model, provider. Each column keeps
 * its biggest names and adds up the rest, so that the diagram stays readable.
 */
export function layoutFlow(rows: UsageSummaryRow[], dimensions: readonly string[], keep = 6, gap = 0.025): Flow {
  const total = rows.reduce((sum, row) => sum + row.costMicros, 0);
  if (total <= 0) return { columns: [], links: [], total: 0 };

  const kept = dimensions.map((dimension) => {
    const sums = new Map<string, number>();
    for (const row of rows)
      sums.set(row.key[dimension] ?? "", (sums.get(row.key[dimension] ?? "") ?? 0) + row.costMicros);
    const sorted = [...sums.entries()].sort((left, right) => right[1] - left[1]);
    return new Set(sorted.slice(0, sorted.length > keep ? keep - 1 : keep).map(([name]) => name));
  });
  const nameOf = (row: UsageSummaryRow, column: number) => {
    const name = row.key[dimensions[column]] ?? "";
    return kept[column].has(name) ? name || "unknown" : other;
  };

  const columns = dimensions.map((_, column) => {
    const sums = new Map<string, number>();
    for (const row of rows) sums.set(nameOf(row, column), (sums.get(nameOf(row, column)) ?? 0) + row.costMicros);
    const names = [...sums.entries()].sort(
      (left, right) => Number(left[0] === other) - Number(right[0] === other) || right[1] - left[1],
    );
    const room = 1 - gap * (names.length - 1);
    let top = 0;
    return names.map(([name, value]) => {
      const node: FlowNode = { column, name, value, top, height: (value / total) * room };
      top += node.height + gap;
      return node;
    });
  });

  const links: FlowLink[] = [];
  for (let column = 0; column + 1 < dimensions.length; column++) {
    const sums = new Map<string, { value: number; models: Map<string, number> }>();
    for (const row of rows) {
      const id = JSON.stringify([nameOf(row, column), nameOf(row, column + 1)]);
      const sum = sums.get(id) ?? { value: 0, models: new Map() };
      sum.value += row.costMicros;
      sum.models.set(row.key.model ?? "", (sum.models.get(row.key.model ?? "") ?? 0) + row.costMicros);
      sums.set(id, sum);
    }
    const used = new Map<FlowNode, number>();
    const find = (index: number, name: string) => columns[index].find((node) => node.name === name) as FlowNode;
    const pairs = [...sums.entries()].map(([id, sum]) => {
      const [left, right] = JSON.parse(id) as [string, string];
      return { from: find(column, left), to: find(column + 1, right), sum };
    });
    // Bands leave and arrive in the order of the nodes, so that they cross as little as possible.
    pairs.sort((left, right) => left.from.top - right.from.top || left.to.top - right.to.top);
    const departures = pairs.map(({ from, sum }) => {
      const offset = used.get(from) ?? 0;
      used.set(from, offset + (sum.value / from.value) * from.height);
      return from.top + offset;
    });
    const order = pairs
      .map((_, index) => index)
      .sort((left, right) => pairs[left].to.top - pairs[right].to.top || pairs[left].from.top - pairs[right].from.top);
    const arrivals = new Map<number, number>();
    for (const index of order) {
      const { to, sum } = pairs[index];
      const offset = used.get(to) ?? 0;
      used.set(to, offset + (sum.value / to.value) * to.height);
      arrivals.set(index, to.top + offset);
    }
    pairs.forEach(({ from, to, sum }, index) => {
      const model = [...sum.models.entries()].sort((left, right) => right[1] - left[1])[0]?.[0] ?? "";
      links.push({
        from,
        to,
        value: sum.value,
        fromTop: departures[index],
        toTop: arrivals.get(index) ?? to.top,
        fromHeight: (sum.value / from.value) * from.height,
        toHeight: (sum.value / to.value) * to.height,
        model,
      });
    });
  }
  return { columns, links, total };
}
