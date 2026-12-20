// Lays out where the money went as bands between columns of names, such as
// program, model and provider. Everything here is plain numbers in pixels,
// so that it can be tested without a browser.
import type { UsageSummaryRow } from "./api/types.gen.ts";

/** How the height of a band follows its amount. */
export type FlowScale = "linear" | "sqrt" | "log";

export interface FlowNode {
  id: string;
  column: number;
  /** The name as the data has it. Empty for a group of small names. */
  name: string;
  /** The names a group of small ones stands for. */
  folded?: string[];
  value: number;
  requests: number;
  /** Pixels from the top of the diagram. */
  top: number;
  height: number;
}

export interface FlowLink {
  id: string;
  from: FlowNode;
  to: FlowNode;
  value: number;
  requests: number;
  /** The model the money went to, which colors the band. */
  model: string;
  /** Where the band leaves and arrives, in pixels from the top. */
  fromTop: number;
  toTop: number;
  height: number;
  /** True when the band would be thinner than it is drawn. */
  floored: boolean;
}

export interface Flow {
  dimensions: readonly string[];
  columns: FlowNode[][];
  links: FlowLink[];
  total: number;
  requests: number;
  /** The height all columns fit in, in pixels. */
  height: number;
  /** How much the bands cross, as the sum of height times height. */
  crossings: number;
  /** The name of a row in a column: its own node, or the group it was folded into. */
  nodeOf: (row: UsageSummaryRow, column: number) => FlowNode;
}

export interface FlowOptions {
  /** The height of all bands of the fullest column together. Gaps and enlarged bands come on top. */
  height: number;
  scale?: FlowScale;
  /** How many names a column shows before the small ones are folded into one. */
  keep?: number;
  /** Columns that show every name. */
  open?: ReadonlySet<number>;
  /** The space between two names, which also is the room for a label. */
  gap?: number;
  /** The thinnest band that can still be seen and pointed at. */
  least?: number;
}

/** No column lists more names than this, also when it is open. */
const most = 24;
/** Up to this many names, every order of a column is tried. */
const tryAll = 7;

const scales: Record<FlowScale, (value: number, smallest: number) => number> = {
  linear: (value) => value,
  sqrt: (value) => Math.sqrt(value),
  // The smallest band is one unit, and each ten times more adds a unit.
  log: (value, smallest) => 1 + Math.log10(value / smallest),
};

export function layoutFlow(rows: UsageSummaryRow[], dimensions: readonly string[], options: FlowOptions): Flow {
  const { height, scale = "linear", keep = 7, open, gap = 14, least = 3 } = options;
  const paying = rows.filter((row) => row.costMicros > 0);
  const total = paying.reduce((sum, row) => sum + row.costMicros, 0);
  const requests = paying.reduce((sum, row) => sum + row.requests, 0);

  // Which names a column shows on their own.
  const columns: FlowNode[][] = dimensions.map((dimension, column) => {
    const sums = new Map<string, { value: number; requests: number }>();
    for (const row of paying) {
      const sum = sums.get(row.key[dimension] ?? "") ?? { value: 0, requests: 0 };
      sum.value += row.costMicros;
      sum.requests += row.requests;
      sums.set(row.key[dimension] ?? "", sum);
    }
    const sorted = [...sums.entries()].sort((left, right) => right[1].value - left[1].value);
    const limit = open?.has(column) ? most : keep;
    const shown = sorted.length > limit ? sorted.slice(0, limit - 1) : sorted;
    const rest = sorted.slice(shown.length);
    const nodes = shown.map(
      ([name, sum]): FlowNode => ({ id: `${column}:${name}`, column, name, ...sum, top: 0, height: 0 }),
    );
    if (rest.length > 0) {
      nodes.push({
        id: `${column}:+`,
        column,
        name: "",
        folded: rest.map(([name]) => name),
        value: rest.reduce((sum, [, entry]) => sum + entry.value, 0),
        requests: rest.reduce((sum, [, entry]) => sum + entry.requests, 0),
        top: 0,
        height: 0,
      });
    }
    return nodes;
  });
  const byName = columns.map((nodes) => {
    const index = new Map<string, FlowNode>();
    for (const node of nodes) for (const name of node.folded ?? [node.name]) index.set(name, node);
    return index;
  });
  const nodeOf = (row: UsageSummaryRow, column: number) =>
    byName[column].get(row.key[dimensions[column]] ?? "") as FlowNode;

  // One band for each pair of neighbors that money went between.
  const links: FlowLink[] = [];
  for (let column = 0; column + 1 < dimensions.length; column++) {
    const sums = new Map<string, FlowLink & { models: Map<string, number> }>();
    for (const row of paying) {
      const [from, to] = [nodeOf(row, column), nodeOf(row, column + 1)];
      const id = `${from.id}>${to.id}`;
      let link = sums.get(id);
      if (!link) {
        link = {
          id,
          from,
          to,
          value: 0,
          requests: 0,
          model: "",
          fromTop: 0,
          toTop: 0,
          height: 0,
          floored: false,
          models: new Map(),
        };
        sums.set(id, link);
      }
      link.value += row.costMicros;
      link.requests += row.requests;
      link.models.set(row.key.model ?? "", (link.models.get(row.key.model ?? "") ?? 0) + row.costMicros);
    }
    for (const { models, ...link } of sums.values()) {
      link.model = [...models.entries()].sort((left, right) => right[1] - left[1])[0]?.[0] ?? "";
      links.push(link);
    }
  }
  if (links.length === 0) {
    return { dimensions, columns: [], links: [], total: 0, requests: 0, height: 0, crossings: 0, nodeOf };
  }

  // Heights. The fullest pair of columns fills the height, and no band is thinner than `least`.
  const smallest = Math.min(...links.map((link) => link.value));
  const size = (link: FlowLink) => scales[scale](link.value, smallest);
  const fullest = Math.max(
    ...dimensions.slice(1).map((_, column) => sumOf(links.filter((link) => link.from.column === column).map(size))),
  );
  for (const link of links) {
    const exact = (size(link) / fullest) * height;
    link.floored = exact < least;
    link.height = Math.max(least, exact);
  }
  // A name is as tall as the taller of its two sides, so that nothing hangs over.
  for (const node of columns.flat()) {
    const arriving = sumOf(links.filter((link) => link.to === node).map((link) => link.height));
    const leaving = sumOf(links.filter((link) => link.from === node).map((link) => link.height));
    node.height = Math.max(arriving, leaving);
  }

  const crossings = arrange(columns, links);

  let tallest = 0;
  for (const nodes of columns) {
    let top = 0;
    for (const node of nodes) {
      node.top = top;
      top += node.height + gap;
    }
    tallest = Math.max(tallest, top - gap);
  }
  // Bands leave and arrive in the order of the names at their other end.
  const position = new Map(columns.flatMap((nodes) => nodes.map((node, index): [FlowNode, number] => [node, index])));
  const place = (node: FlowNode) => position.get(node) ?? 0;
  for (const node of columns.flat()) {
    let leaving = node.top;
    for (const link of links
      .filter((candidate) => candidate.from === node)
      .sort((left, right) => place(left.to) - place(right.to))) {
      link.fromTop = leaving;
      leaving += link.height;
    }
    let arriving = node.top;
    for (const link of links
      .filter((candidate) => candidate.to === node)
      .sort((left, right) => place(left.from) - place(right.from))) {
      link.toTop = arriving;
      arriving += link.height;
    }
  }

  return { dimensions, columns, links, total, requests, height: tallest, crossings, nodeOf };
}

function sumOf(values: number[]): number {
  return values.reduce((sum, value) => sum + value, 0);
}

/**
 * How much bands cross with the columns in this order. Two bands cross when
 * their ends are in opposite order, and a crossing of two wide bands is worse
 * than one of two hairlines, so each counts as height times height.
 */
export function crossingsOf(columns: FlowNode[][], links: FlowLink[]): number {
  const position = new Map(columns.flatMap((nodes) => nodes.map((node, index): [FlowNode, number] => [node, index])));
  const place = (node: FlowNode) => position.get(node) ?? 0;
  let sum = 0;
  for (let first = 0; first < links.length; first++) {
    for (let second = first + 1; second < links.length; second++) {
      const [left, right] = [links[first], links[second]];
      if (left.from.column !== right.from.column) continue;
      if ((place(left.from) - place(right.from)) * (place(left.to) - place(right.to)) < 0) {
        sum += left.height * right.height;
      }
    }
  }
  return sum;
}

/**
 * Orders the names so that bands cross as little as possible. The middle
 * column keeps the most expensive on top, which is the order people expect.
 * The columns beside it are then ordered around it: every order is tried when
 * there are few names, and the most expensive stay on top when two orders are
 * equally good. A group of small names always stays last.
 */
function arrange(columns: FlowNode[][], links: FlowLink[]): number {
  const anchor = Math.floor((columns.length - 1) / 2);
  const outward = columns
    .map((_, column) => column)
    .filter((column) => column !== anchor)
    .sort((left, right) => Math.abs(left - anchor) - Math.abs(right - anchor));
  for (const column of outward) {
    const fixed = columns[column].filter((node) => node.folded);
    const free = columns[column].filter((node) => !node.folded);
    // Only bands that touch this column can change.
    const near = links.filter((link) => link.from.column === column || link.to.column === column);
    const cost = (order: FlowNode[]) => {
      columns[column] = [...order, ...fixed];
      return crossingsOf(columns, near);
    };
    let best = free;
    let lowest = cost(free);
    const candidates = free.length <= tryAll ? permutations(free) : [byNeighbors(free, columns, near)];
    for (const order of candidates) {
      const crossing = cost(order);
      // Orders come with the most expensive first, so an equal one later never wins.
      if (crossing < lowest - 1e-9) [best, lowest] = [order, crossing];
    }
    columns[column] = [...best, ...fixed];
  }
  return crossingsOf(columns, links);
}

/** Every order of a list, starting with the one it is in. */
function* permutations<T>(items: T[]): Generator<T[]> {
  if (items.length <= 1) {
    yield items;
    return;
  }
  for (let index = 0; index < items.length; index++) {
    const rest = [...items.slice(0, index), ...items.slice(index + 1)];
    for (const tail of permutations(rest)) yield [items[index], ...tail];
  }
}

/** For many names: each goes where its money goes on average. */
function byNeighbors(free: FlowNode[], columns: FlowNode[][], links: FlowLink[]): FlowNode[] {
  const position = new Map(columns.flatMap((nodes) => nodes.map((node, index): [FlowNode, number] => [node, index])));
  const center = (node: FlowNode) => {
    let [weight, sum] = [0, 0];
    for (const link of links) {
      const other = link.from === node ? link.to : link.to === node ? link.from : undefined;
      if (!other) continue;
      weight += link.height;
      sum += link.height * (position.get(other) ?? 0);
    }
    return weight ? sum / weight : 0;
  };
  const centers = new Map(free.map((node) => [node, center(node)]));
  return [...free].sort((left, right) => (centers.get(left) ?? 0) - (centers.get(right) ?? 0));
}

/** What is pointed at: a name, or a band between two. */
export type FlowTarget = { node: FlowNode; link?: undefined } | { link: FlowLink; node?: undefined };

export interface Trace {
  value: number;
  requests: number;
  /** The part of each band that the target's money runs through, by the band's id. */
  links: Map<string, number>;
  /** The same for names, by their id. */
  nodes: Map<string, number>;
  /** The rows behind it, most expensive first. */
  rows: UsageSummaryRow[];
}

/**
 * Follows the money of a name or a band through every column: which part of
 * each other band is the same money.
 */
export function traceFlow(rows: UsageSummaryRow[], flow: Flow, target: FlowTarget): Trace {
  const wanted = target.link ? [target.link.from, target.link.to] : [target.node];
  const matching = rows.filter(
    (row) => row.costMicros > 0 && wanted.every((node) => flow.nodeOf(row, node.column) === node),
  );
  const trace: Trace = {
    value: sumOf(matching.map((row) => row.costMicros)),
    requests: sumOf(matching.map((row) => row.requests)),
    links: new Map(),
    nodes: new Map(),
    rows: [...matching].sort((left, right) => right.costMicros - left.costMicros),
  };
  for (const row of matching) {
    for (let column = 0; column < flow.dimensions.length; column++) {
      const node = flow.nodeOf(row, column);
      trace.nodes.set(node.id, (trace.nodes.get(node.id) ?? 0) + row.costMicros / node.value);
      if (column + 1 === flow.dimensions.length) continue;
      const id = `${node.id}>${flow.nodeOf(row, column + 1).id}`;
      const link = flow.links.find((candidate) => candidate.id === id);
      if (link) trace.links.set(id, (trace.links.get(id) ?? 0) + row.costMicros / link.value);
    }
  }
  return trace;
}

/** The outline of a band from (x1, top1) to (x2, top2). */
export function bandPath(x1: number, x2: number, top1: number, top2: number, height: number): string {
  const middle = (x1 + x2) / 2;
  const [bottom1, bottom2] = [top1 + height, top2 + height];
  return `M${x1},${top1}C${middle},${top1} ${middle},${top2} ${x2},${top2}L${x2},${bottom2}C${middle},${bottom2} ${middle},${bottom1} ${x1},${bottom1}Z`;
}

/** The line through the middle of a band, for a thread and for a wide place to point at. */
export function threadPath(x1: number, x2: number, top1: number, top2: number, height: number): string {
  const middle = (x1 + x2) / 2;
  const [y1, y2] = [top1 + height / 2, top2 + height / 2];
  return `M${x1},${y1}C${middle},${y1} ${middle},${y2} ${x2},${y2}`;
}
