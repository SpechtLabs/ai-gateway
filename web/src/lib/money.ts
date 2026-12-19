/** Reads dollars with up to six decimals, without rounding errors. */
export function dollarsToMicros(text: string): number | undefined {
  const [, whole, fraction = ""] = /^\$?(\d{1,9})(?:\.(\d{1,6}))?$/.exec(text.trim()) ?? [];
  if (whole === undefined) return undefined;
  return Number(whole) * 1_000_000 + Number(fraction.padEnd(6, "0"));
}
