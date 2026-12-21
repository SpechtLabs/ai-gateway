// Turns the API's numbers into text. Money stays a whole number of
// millionths of a dollar until the last step.

/** Splits an amount, so that the cents can be set quieter than the dollars. */
export function moneyParts(micros: number): { sign: string; dollars: string; cents: string } {
  const sign = micros < 0 ? "-" : "";
  const amount = Math.abs(Math.round(micros));
  // Small amounts would all read $0.00, so they get four decimals.
  const decimals = amount > 0 && amount < 10_000 ? 4 : 2;
  const step = 10 ** (6 - decimals);
  const rounded = Math.round(amount / step);
  const perDollar = 10 ** decimals;
  return {
    sign,
    dollars: `$${Math.floor(rounded / perDollar).toLocaleString("en-US")}`,
    cents: `.${String(rounded % perDollar).padStart(decimals, "0")}`,
  };
}

/** 1234567 becomes $1.23. */
export function money(micros: number): string {
  if (micros > 0 && micros < 50) return "<$0.0001";
  const { sign, dollars, cents } = moneyParts(micros);
  return sign + dollars + cents;
}

/** Whole dollars without the cents, for limits and axes: $40, $2.5K. */
export function shortMoney(micros: number): string {
  const dollars = micros / 1_000_000;
  if (dollars >= 10_000) return `$${compact(dollars)}`;
  return Number.isInteger(dollars) ? `$${dollars.toLocaleString("en-US")}` : money(micros);
}

/** 1234 becomes 1.2K. */
export function compact(value: number): string {
  for (const [size, suffix] of [
    [1e9, "B"],
    [1e6, "M"],
    [1e3, "K"],
  ] as const) {
    // 999,950 rounds to 1000.0K, so the next unit starts a little earlier.
    if (value >= size * 0.99995) {
      const scaled = value / size;
      return `${scaled >= 99.95 ? Math.round(scaled) : Number(scaled.toFixed(1))}${suffix}`;
    }
  }
  return String(Math.round(value));
}

export function count(value: number): string {
  return value.toLocaleString("en-US");
}

/** A share between 0 and 1. Never says 100% or 0% when it isn't quite. */
export function percent(share: number): string {
  if (share > 0 && share < 0.01) return "<1%";
  if (share < 1 && share > 0.99) return ">99%";
  return `${Math.round(share * 100)}%`;
}

/** How long something is kept, from a number of hours: an hour, 36 hours, 3 days. */
export function span(hours: number): string {
  if (hours === 1) return "an hour";
  return hours % 24 === 0 && hours >= 48 ? `${hours / 24} days` : `${hours} hours`;
}

/** 340 ms, 2.4 s, 1m 12s, 2h 05m, 3d 4h. */
export function duration(millis: number): string {
  if (millis < 1_000) return `${Math.max(0, Math.round(millis))} ms`;
  if (millis < 59_950) return `${(millis / 1_000).toFixed(1)} s`;
  const seconds = Math.round(millis / 1_000);
  if (seconds < 3_600) return `${Math.floor(seconds / 60)}m ${pad(seconds % 60)}s`;
  const minutes = Math.round(seconds / 60);
  if (minutes < 1_440) return `${Math.floor(minutes / 60)}h ${pad(minutes % 60)}m`;
  const hours = Math.round(minutes / 60);
  return `${Math.floor(hours / 24)}d ${hours % 24}h`;
}

function pad(value: number): string {
  return String(value).padStart(2, "0");
}

const clock = new Intl.DateTimeFormat("en-GB", { hour: "2-digit", minute: "2-digit" });
const clockSeconds = new Intl.DateTimeFormat("en-GB", { hour: "2-digit", minute: "2-digit", second: "2-digit" });
const weekday = new Intl.DateTimeFormat("en-GB", { weekday: "short" });
const monthDay = new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short" });
const monthDayYear = new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short", year: "numeric" });
const utcDay = new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short", timeZone: "UTC" });

/** The time of day, in the reader's timezone. */
export function timeOfDay(time: string | number, withSeconds = false): string {
  return (withSeconds ? clockSeconds : clock).format(new Date(time));
}

/** The shortest form that is still clear: 14:02, Tue 14:02, 3 Dec 14:02. */
export function moment(time: string, now: number): string {
  const date = new Date(time);
  const today = new Date(now);
  if (date.toDateString() === today.toDateString()) return clock.format(date);
  const apart = Math.abs(now - date.getTime());
  if (apart < 6 * 86_400_000) return `${weekday.format(date)} ${clock.format(date)}`;
  if (date.getFullYear() === today.getFullYear()) return `${monthDay.format(date)} ${clock.format(date)}`;
  return monthDayYear.format(date);
}

/** The whole time, for titles. */
export function fullTime(time: string): string {
  return new Date(time).toLocaleString("en-GB", { dateStyle: "full", timeStyle: "long" });
}

/** A day of the usage summary. Those are UTC days, like the key says. */
export function dayLabel(day: string): string {
  return utcDay.format(new Date(`${day}T00:00:00Z`));
}
