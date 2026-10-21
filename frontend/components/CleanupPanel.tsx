"use client";

import { useCallback, useEffect, useState } from "react";
import { adjustTimes, getCleanup, resolveCleanup } from "@/lib/api";
import type { CleanupSuggestion } from "@/lib/types";

// Post-competition review: recorded times that can't be what really happened
// (forgot to advance, advanced early, left running over lunch...) with a
// proposed correction. Applying one is a normal PATCH .../times, so it shows
// up as "adjust" in the operator log and the original clicks stay on record.

const badge = {
  high: "bg-emerald-100 text-emerald-800 dark:bg-emerald-950/60 dark:text-emerald-300",
  low: "bg-amber-100 text-amber-800 dark:bg-amber-950/60 dark:text-amber-300",
  "": "bg-neutral-200 text-neutral-700 dark:bg-neutral-800 dark:text-neutral-300",
};
const badgeText = { high: "fix", low: "guess", "": "check by hand" };

/** review-only items carry no suggested times: nothing to apply */
function hasFix(s: CleanupSuggestion): boolean {
  return !!s.confidence && (!!s.suggested_start_utc || !!s.suggested_end_utc);
}

function span(start: string | null, end: string | null): string {
  return start || end ? `${start ?? "·"}–${end ?? "·"}` : "not recorded";
}

export function CleanupPanel({
  compId,
  rev,
  onApplied,
}: {
  compId: string;
  /** changes whenever the report reloads (e.g. after a manual adjust) */
  rev: number;
  onApplied: () => Promise<void> | void;
}) {
  const [items, setItems] = useState<CleanupSuggestion[] | null>(null);
  const [busy, setBusy] = useState<number | "all" | null>(null);
  const [err, setErr] = useState("");

  const load = useCallback(async () => {
    try {
      setItems((await getCleanup(compId)).suggestions ?? []);
    } catch (e) {
      setErr(String(e));
    }
  }, [compId]);

  useEffect(() => {
    void load();
  }, [load, rev]);

  const apply = async (list: CleanupSuggestion[]) => {
    for (const s of list) {
      await adjustTimes(
        compId,
        s.activity_id,
        s.suggested_start_utc,
        s.suggested_end_utc,
      );
    }
  };

  const run = async (key: number | "all", fn: () => Promise<void>) => {
    setBusy(key);
    setErr("");
    try {
      await fn();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(null);
      await onApplied(); // reloads the report, which bumps rev -> reloads us
    }
  };

  if (err && !items)
    return (
      <div className="mb-4 text-sm text-red-600">
        Cleanup unavailable: {err}
      </div>
    );
  const visible = items ?? [];
  // nothing left to look at (none found, or all applied/resolved): no panel
  if (visible.length === 0) return null;

  const safe = visible.filter((s) => s.confidence === "high");
  const fixes = visible.filter(hasFix).length;

  return (
    <details
      open
      className="mb-5 rounded-xl border border-neutral-300 bg-white print:hidden dark:border-neutral-700 dark:bg-neutral-900"
    >
      <summary className="cursor-pointer px-4 py-3 text-sm font-semibold">
        Data cleanup
        <span className="ml-2 text-[12.5px] font-normal text-neutral-500">
          {fixes} suggested correction{fixes === 1 ? "" : "s"} ·{" "}
          {visible.length - fixes} to check by hand
        </span>
      </summary>
      <div className="border-t border-neutral-200 px-4 py-3 dark:border-neutral-800">
        <div className="mb-3 flex flex-wrap items-center gap-3 text-[12.5px] text-neutral-500">
          <span>
            Times the clicks can&apos;t explain. <b>fix</b>: an obvious operator
            mistake; <b>guess</b>: plausible, double-check it. Applying is
            logged as an adjust and can be changed again below; <b>resolved</b>
            keeps the recorded times and stops flagging it.
          </span>
          <span className="flex-1" />
          {safe.length > 0 && (
            <button
              onClick={() => void run("all", () => apply(safe))}
              disabled={busy !== null}
              className="rounded-lg border border-neutral-300 px-2.5 py-1.5 text-sm font-semibold text-blue-600 disabled:opacity-50 dark:border-neutral-700 dark:text-blue-400"
            >
              {busy === "all" ? "applying…" : `Apply all ${safe.length} fixes`}
            </button>
          )}
        </div>
        {err && <div className="mb-2 text-[12.5px] text-red-600">{err}</div>}
        <div className="overflow-x-auto">
          <table className="w-full min-w-140 border-collapse text-[13px]">
            <thead>
              <tr className="border-b border-neutral-200 text-[11px] uppercase tracking-wide text-neutral-400 dark:border-neutral-800">
                <th className="px-2 py-1.5 text-left font-semibold">When</th>
                <th className="px-2 py-1.5 text-left font-semibold">
                  Activity
                </th>
                <th className="px-2 py-1.5 text-left font-semibold">
                  Recorded → suggested
                </th>
                <th className="px-2 py-1.5 text-left font-semibold">Why</th>
                <th />
              </tr>
            </thead>
            <tbody className="divide-y divide-neutral-200 dark:divide-neutral-800">
              {visible.map((s) => (
                <tr key={s.activity_id} className="align-top">
                  <td className="whitespace-nowrap px-2 py-2">
                    Day {s.day_number} · {s.scheduled_start_hm}
                    <div className="text-neutral-500">{s.room}</div>
                  </td>
                  <td className="px-2 py-2">
                    {s.name}
                    <div>
                      <span
                        className={`mt-0.5 inline-block rounded px-1.5 text-[11px] font-semibold ${badge[s.confidence || ""]}`}
                      >
                        {badgeText[s.confidence || ""]}
                      </span>
                    </div>
                  </td>
                  <td className="whitespace-nowrap px-2 py-2 tabular-nums">
                    <span className="text-neutral-500">
                      {span(s.actual_start_hm, s.actual_end_hm)}
                    </span>
                    {hasFix(s) && (
                      <>
                        {" → "}
                        <b>{span(s.suggested_start_hm, s.suggested_end_hm)}</b>
                      </>
                    )}
                    <div className="text-neutral-500">
                      planned {s.scheduled_start_hm}–{s.scheduled_end_hm}
                    </div>
                  </td>
                  <td className="px-2 py-2 text-neutral-600 dark:text-neutral-400">
                    {s.issues.map((i, n) => (
                      <div key={n}>{i.message}</div>
                    ))}
                  </td>
                  <td className="whitespace-nowrap px-2 py-2 text-right">
                    {hasFix(s) && (
                      <button
                        onClick={() =>
                          void run(s.activity_id, () => apply([s]))
                        }
                        disabled={busy !== null}
                        className="font-semibold text-blue-600 disabled:opacity-50 dark:text-blue-400"
                      >
                        {busy === s.activity_id ? "applying…" : "apply"}
                      </button>
                    )}
                    <button
                      onClick={() =>
                        void run(s.activity_id, () =>
                          resolveCleanup(compId, s.activity_id),
                        )
                      }
                      disabled={busy !== null}
                      className="ml-2 text-neutral-500 disabled:opacity-50"
                      title="keep the recorded times as they are; this won't be flagged again (logged)"
                    >
                      resolved
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    </details>
  );
}
