// Charts color models by line, not by name: there are more models than colors
// people can tell apart, and a line keeps its color when a version changes.
// The order is the order of the chart palette, which was checked for color
// blindness between neighbors.

const lines = [
  { id: "opus", label: "Claude Opus", matches: /^claude-opus/ },
  { id: "gpt-sol", label: "GPT Sol", matches: /^gpt-.*sol/ },
  { id: "sonnet", label: "Claude Sonnet", matches: /^claude-sonnet/ },
  { id: "haiku", label: "Claude Haiku", matches: /^claude-haiku/ },
  { id: "gpt", label: "Other GPT", matches: /^gpt-/ },
  { id: "open", label: "DeepSeek, Kimi, GLM, MiniMax", matches: /^(deepseek|kimi|glm|minimax|qwen)/ },
  { id: "fable", label: "Claude Fable", matches: /^claude-fable/ },
  { id: "other", label: "Other models", matches: /./ },
] as const;

export interface ModelLine {
  id: string;
  label: string;
  /** Goes into the CSS class names `fill-series-1` and `bg-series-1`. */
  slot: number;
}

export const modelLines: readonly ModelLine[] = lines.map(({ id, label }, index) => ({ id, label, slot: index + 1 }));

export function modelLine(model: string): ModelLine {
  const index = lines.findIndex((line) => line.matches.test(model));
  return modelLines[index === -1 ? modelLines.length - 1 : index];
}

// Tailwind only finds whole class names.
export const fillClass = [
  "",
  "fill-series-1",
  "fill-series-2",
  "fill-series-3",
  "fill-series-4",
  "fill-series-5",
  "fill-series-6",
  "fill-series-7",
  "fill-series-8",
];
export const backgroundClass = [
  "",
  "bg-series-1",
  "bg-series-2",
  "bg-series-3",
  "bg-series-4",
  "bg-series-5",
  "bg-series-6",
  "bg-series-7",
  "bg-series-8",
];
