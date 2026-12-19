import { type ClassValue, clsx } from "clsx";
import { extendTailwindMerge } from "tailwind-merge";

// The type scale has its own names, which would otherwise count as colors.
const merge = extendTailwindMerge({
  extend: { classGroups: { "font-size": [{ text: ["body", "small", "title", "figure"] }] } },
});

export function cn(...inputs: ClassValue[]): string {
  return merge(clsx(inputs));
}
