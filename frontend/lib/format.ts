// Time + delta formatting

export function fmtHM(iso: string | null | undefined, tz: string): string {
  if (!iso) return "";
  try {
    return new Intl.DateTimeFormat("en-GB", {
      hour: "2-digit",
      minute: "2-digit",
      timeZone: tz,
    }).format(new Date(iso));
  } catch {
    return "";
  }
}

export function fmtDay(iso: string | null | undefined, tz: string): string {
  if (!iso) return "";
  try {
    return new Intl.DateTimeFormat("en-GB", {
      weekday: "short",
      timeZone: tz,
    }).format(new Date(iso));
  } catch {
    return "";
  }
}

export function nowClock(tz: string): string {
  return fmtHM(new Date().toISOString(), tz);
}

/** venue-local calendar date as "YYYY-MM-DD", for same-day comparisons */
export function localDateKey(iso: string, tz: string): string {
  return new Intl.DateTimeFormat("en-CA", { timeZone: tz }).format(
    new Date(iso),
  );
}

export function minsFromNow(iso: string): number {
  return (new Date(iso).getTime() - Date.now()) / 60000;
}

export function minsSince(iso: string): number {
  return -minsFromNow(iso);
}

export function startedLateMin(a: {
  actual_start: string | null;
  scheduled_start: string;
}): number {
  if (!a.actual_start) return 0;
  return (
    (new Date(a.actual_start).getTime() -
      new Date(a.scheduled_start).getTime()) /
    60000
  );
}

/** "3 min", "1h 12m", "2 days", "now" */
export function human(mins: number): string {
  const m = Math.round(Math.abs(mins));
  if (m < 1) return "now";
  if (m < 60) return `${m} min`;
  if (m < 1440) {
    const h = Math.floor(m / 60);
    const r = m % 60;
    return r ? `${h}h ${r}m` : `${h}h`;
  }
  const d = Math.round(m / 1440);
  return `${d} ${d === 1 ? "day" : "days"}`;
}

/** relative label, but only within `win` minutes of now */
export function soon(iso: string, win = 720): string {
  const m = minsFromNow(iso);
  if (Math.abs(m) > win) return "";
  return m >= 0 ? `in ${human(m)}` : `${human(m)} late`;
}

/** signed whole minutes, "+4m" / "-2m" / "0m", then "+1h 25m" past an hour
 * (the CSV keeps the exact decimals), with a sign class */
export function deltaLabel(v: number | null): {
  text: string;
  cls: "late" | "early" | "flat";
} {
  if (v === null || v === undefined) return { text: "·", cls: "flat" };
  const cls = v > 1.5 ? "late" : v < -1.5 ? "early" : "flat";
  const m = Math.round(Math.abs(v));
  const sign = m === 0 ? "" : v > 0 ? "+" : "-";
  return { text: `${sign}${m < 60 ? `${m}m` : human(m)}`, cls };
}

/** ISO UTC -> "YYYY-MM-DDTHH:MM" in the browser's local zone, for <input type=datetime-local> */
export function toDatetimeLocal(iso: string): string {
  const d = new Date(iso);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** datetime-local string (browser zone) -> ISO UTC */
export function fromDatetimeLocal(s: string): string {
  return new Date(s).toISOString();
}
