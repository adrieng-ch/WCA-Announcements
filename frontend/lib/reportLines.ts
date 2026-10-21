import type { ReportActivity } from "@/lib/types";

// Shared by the report's table and timeline: folding a stage's groups into
// rounds, and the small time helpers both need.

export type Line =
  { a: ReportActivity } | { key: string; groups: ReportActivity[] };

/** a stage's rows with each round's groups folded into one line, placed
 * where its first group was; rounds without groups and logistics as-is */
export function linesOf(rows: ReportActivity[]): Line[] {
  const out: Line[] = [];
  const byRound = new Map<string, ReportActivity[]>();
  for (const a of rows) {
    if (a.group_number == null || !a.round_code || a.derived) {
      out.push({ a });
      continue;
    }
    let groups = byRound.get(a.round_code);
    if (!groups) {
      groups = [];
      byRound.set(a.round_code, groups);
      out.push({ key: `round:${a.round_code}`, groups });
    }
    groups.push(a);
  }
  // a single group isn't worth folding
  return out.map((l) =>
    "groups" in l && l.groups.length === 1 ? { a: l.groups[0] } : l,
  );
}

export const ms = (iso: string) => new Date(iso).getTime();
export const round1 = (v: number) => Math.round(v * 10) / 10;
/** minutes b-a, like the backend's deltas (positive = late / longer) */
export const minsBetween = (a: string, b: string) =>
  round1((ms(b) - ms(a)) / 60000);

export function pick(
  groups: ReportActivity[],
  get: (a: ReportActivity) => string | null,
  latest: boolean,
): ReportActivity | null {
  let best: ReportActivity | null = null;
  for (const g of groups) {
    const v = get(g);
    if (!v) continue;
    const b = best && get(best);
    if (!b || (latest ? ms(v) > ms(b) : ms(v) < ms(b))) best = g;
  }
  return best;
}
