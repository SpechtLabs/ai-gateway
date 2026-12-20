// Spend as rings: who spent it in the inner ring, on what in the next one.
// This file builds the tree and turns it into arcs. It draws nothing.
import type { UsageSummaryRow } from "./api/types.gen.ts";

export interface Level {
  /** What a slice of this ring is, for labels: "person", "model". */
  kind: string;
  /** Several of them: "people", "models". */
  plural: string;
  /** The value that tells slices apart. */
  key: (row: UsageSummaryRow) => string;
  /** What to show, when it differs from the key. */
  label?: (row: UsageSummaryRow) => string;
  /** The name of the key in a filter. Without it a slice can't be searched for. */
  property?: string;
  /** The model whose line colors the slice. Without it the slice is neutral. */
  model?: (row: UsageSummaryRow) => string;
}

export interface Slice {
  id: string;
  key: string;
  label: string;
  kind: string;
  plural: string;
  property?: string;
  model?: string;
  value: number;
  requests: number;
  parent?: Slice;
  /** Most expensive first. */
  children: Slice[];
  /** Set for a group of small slices: the slices it stands for. */
  members?: Slice[];
  /**
   * Set for what the gateway added up instead of listing it: everyone beyond
   * the people it named. Its parts are known, its members are not.
   */
  rest?: boolean;
  /** How many the rest stands for, where the gateway said so. */
  stands?: number;
}

/** What the gateway left unnamed: the values of `property` beyond the largest, and how many they are. */
export interface Rest {
  property: string;
  count?: number;
}

/** Builds the tree: one ring per level, most expensive first. */
export function buildTree(rows: UsageSummaryRow[], levels: Level[], label: string, unnamed?: Rest): Slice {
  const root: Slice = {
    id: "",
    key: "",
    label,
    kind: "everything",
    plural: "everything",
    value: 0,
    requests: 0,
    children: [],
  };
  const index = new Map<string, Slice>();
  for (const row of rows) {
    if (row.costMicros <= 0) continue;
    root.value += row.costMicros;
    root.requests += row.requests;
    let parent = root;
    for (const level of levels) {
      const key = level.key(row);
      const id = `${parent.id}/${key}`;
      let slice = index.get(id);
      if (!slice) {
        const rest = key === "" && unnamed !== undefined && level.property === unnamed.property;
        slice = {
          id,
          key,
          label: rest ? `other ${level.plural}` : level.label?.(row) || key || "unknown",
          rest: rest || undefined,
          // Only the innermost ring counts everyone. Further out, nobody knows how many of them belong here.
          stands: rest && parent === root ? unnamed.count : undefined,
          kind: level.kind,
          plural: level.plural,
          property: level.property,
          model: level.model?.(row),
          value: 0,
          requests: 0,
          parent,
          children: [],
        };
        index.set(id, slice);
        parent.children.push(slice);
      }
      slice.value += row.costMicros;
      slice.requests += row.requests;
      parent = slice;
    }
  }
  const sort = (slice: Slice) => {
    // The rest comes last however large it is: it is no one in particular.
    slice.children.sort(
      (left, right) => Number(left.rest ?? false) - Number(right.rest ?? false) || right.value - left.value,
    );
    slice.children.forEach(sort);
  };
  sort(root);
  return root;
}

/**
 * What a slice shows one ring further out. A group of small slices shows
 * what its members spent together, so that "12 smaller people" still says
 * which models they used.
 */
export function outward(slice: Slice): Slice[] {
  if (!slice.members) return slice.children;
  const merged = new Map<string, Slice>();
  for (const child of slice.members.flatMap((member) => member.children)) {
    const sum = merged.get(child.key);
    if (sum) {
      sum.value += child.value;
      sum.requests += child.requests;
    } else {
      merged.set(child.key, { ...child, id: `${slice.id}/${child.key}`, parent: slice, children: [] });
    }
  }
  return [...merged.values()].sort((left, right) => right.value - left.value);
}

/** What the middle shows after a slice was opened: its members for a group, else its children. */
export function inside(slice: Slice): Slice[] {
  return slice.members ?? slice.children;
}

/**
 * Splits siblings into those wide enough to point at and one group for the
 * rest. A single small slice stays as it is: a group of one explains nothing.
 */
export function fold(parent: Slice, slices: Slice[], share: (slice: Slice) => number, least: number): Slice[] {
  // The rest stays what it is. In a group it would look as if it could be opened into names.
  const small = slices.filter((slice) => !slice.rest && share(slice) < least);
  if (small.length < 2) return slices;
  const group: Slice = {
    id: `${parent.id}/+`,
    key: "",
    label: `${small.length} smaller`,
    kind: small[0].kind,
    plural: small[0].plural,
    value: small.reduce((sum, slice) => sum + slice.value, 0),
    requests: small.reduce((sum, slice) => sum + slice.requests, 0),
    parent,
    children: [],
    members: small,
  };
  return [
    ...slices.filter((slice) => !slice.rest && share(slice) >= least),
    group,
    ...slices.filter((slice) => slice.rest),
  ];
}

export interface Arc {
  slice: Slice;
  /** 1 is the innermost ring. */
  ring: number;
  /** Angles in turns: 0 is 12 o'clock, 0.25 is 3 o'clock. */
  start: number;
  end: number;
  /** The arc one ring further in that this one belongs to. */
  parent?: Arc;
}

/**
 * The arcs around a slice, ring by ring. Slices narrower than `least` (a
 * share of the full turn, which may differ by ring) are folded into one
 * group per parent, and a slice too narrow for the next ring is not split.
 */
export function arcsOf(root: Slice, rings: number, least: number | ((ring: number) => number)): Arc[] {
  const leastOf = typeof least === "number" ? () => least : least;
  const arcs: Arc[] = [];
  const total = root.value || 1;
  const place = (parent: Slice, children: Slice[], from: number, ring: number, above?: Arc) => {
    let start = from;
    for (const slice of fold(parent, children, (child) => child.value / total, leastOf(ring))) {
      const arc: Arc = { slice, ring, start, end: start + slice.value / total, parent: above };
      arcs.push(arc);
      if (ring < rings && arc.end - arc.start >= leastOf(ring + 1)) {
        place(slice, outward(slice), start, ring + 1, arc);
      }
      start = arc.end;
    }
  };
  place(root, inside(root), 0, 1);
  return arcs;
}

/**
 * The radius where each ring ends, for a hole of `hole` and an outer radius
 * of `radius`. Every ring has the same area, so the same share of the money
 * is the same amount of ink in every ring. With rings of equal thickness the
 * outer ones would look larger than they are.
 */
export function ringRadii(hole: number, radius: number, rings: number): number[] {
  return Array.from({ length: rings + 1 }, (_, ring) =>
    Math.sqrt(hole ** 2 + (ring * (radius ** 2 - hole ** 2)) / rings),
  );
}

function point(radius: number, turn: number): string {
  const angle = turn * 2 * Math.PI;
  return `${(radius * Math.sin(angle)).toFixed(2)},${(-radius * Math.cos(angle)).toFixed(2)}`;
}

/** The outline of an arc around (0, 0). A whole turn is drawn as two halves. */
export function arcPath(inner: number, outer: number, start: number, end: number): string {
  if (end - start >= 0.9999) {
    const half = (start + end) / 2;
    return `${arcPath(inner, outer, start, half)}${arcPath(inner, outer, half, start + 1)}`;
  }
  const large = end - start > 0.5 ? 1 : 0;
  return (
    `M${point(outer, start)}A${outer},${outer} 0 ${large} 1 ${point(outer, end)}` +
    `L${point(inner, end)}A${inner},${inner} 0 ${large} 0 ${point(inner, start)}Z`
  );
}

/** The middle of an arc, where a label goes. */
export function arcCenter(inner: number, outer: number, start: number, end: number): [number, number] {
  const angle = (start + end) * Math.PI;
  const radius = (inner + outer) / 2;
  return [radius * Math.sin(angle), -radius * Math.cos(angle)];
}

/**
 * Whether a label of this width fits into an arc when it is set level. At
 * the top and bottom of the circle the text runs along the arc, at the sides
 * across the ring.
 */
export function labelFits(width: number, inner: number, outer: number, start: number, end: number): boolean {
  const angle = (start + end) * Math.PI;
  const along = (end - start) * 2 * Math.PI * ((inner + outer) / 2);
  const across = outer - inner;
  const level = Math.abs(Math.cos(angle)) * along + Math.abs(Math.sin(angle)) * across;
  const upright = Math.abs(Math.sin(angle)) * along + Math.abs(Math.cos(angle)) * across;
  return width + 10 <= Math.min(level, along + across) && upright >= 18;
}

/** The way from the root to a slice, without the root. */
export function pathOf(slice: Slice): Slice[] {
  const path: Slice[] = [];
  for (let at: Slice | undefined = slice; at?.parent; at = at.parent) path.unshift(at);
  return path;
}
