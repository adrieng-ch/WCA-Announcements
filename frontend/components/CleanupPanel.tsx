"use client";

import { Fragment, useCallback, useEffect, useState } from "react";
import {
  adjustTimes,
  getCleanup,
  resolveCleanup,
  unresolveCleanup,
} from "@/lib/api";
import type { Cleanup, CleanupSuggestion } from "@/lib/types";
import { CLEANUP_ID } from "@/components/WrapUp";

// Post-competition review: recorded times that can't be what really happened
// (forgot to advance, advanced early, left running over lunch...) with a
// proposed correction. Applying one is a normal PATCH .../times, so it shows
// up as "adjust" in the operator log and the original clicks stay on record.
// Items marked resolved live in their own tab, where they can be reopened.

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

/** batch members gathered where the batch first appears; singles as-is */
function entriesOf(
  rows: CleanupSuggestion[],
): { batch?: string; items: CleanupSuggestion[] }[] {
  const out: { batch?: string; items: CleanupSuggestion[] }[] = [];
  const byBatch = new Map<string, CleanupSuggestion[]>();
  for (const r of rows) {
    if (!r.batch) {
      out.push({ items: [r] });
      continue;
    }
    let items = byBatch.get(r.batch);
    if (!items) {
      items = [];
      byBatch.set(r.batch, items);
      out.push({ batch: r.batch, items });
    }
    items.push(r);
  }
  return out;
}

/** "Pyraminx, Round 1, Group 3" -> "Pyraminx, Round 1" */
function roundName(x: CleanupSuggestion): string {
  return x.name.replace(/, Group \d+.*$/, "");
}

/** the issue kind a batch is about, from its id ("round:..." / "slot:...") */
function batchKind(batch: string): string {
  return batch.startsWith("slot:") ? "desync" : "round_overrun";
}

/** the batch's own explanation, once (identical apart from the stage) */
function batchMessage(batch: string, items: CleanupSuggestion[]): string {
  const kind = batchKind(batch);
  const m = items.flatMap((x) => x.issues).find((i) => i.kind === kind);
  return m?.message ?? "";
}

type Tab = "review" | "resolved";
/** what's in flight: "all", or "<action>:<activity id>" */
type Busy = string | null;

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
  const [data, setData] = useState<Cleanup | null>(null);
  const [tab, setTab] = useState<Tab>("review");
  // null until the user toggles it: then open iff there's something to review
  const [open, setOpen] = useState<boolean | null>(null);
  const [busy, setBusy] = useState<Busy>(null);
  const [err, setErr] = useState("");

  const load = useCallback(async () => {
    try {
      setData(await getCleanup(compId));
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

  const run = async (key: string, fn: () => Promise<void>) => {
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

  if (err && !data)
    return (
      <div className="mb-4 text-sm text-red-600">
        Cleanup unavailable: {err}
      </div>
    );
  const review = data?.suggestions ?? [];
  const resolved = data?.resolved ?? [];
  // An API from before the Resolved tab sends no `resolved` at all: say so,
  // rather than vanishing once everything's resolved.
  if (data && !("resolved" in data))
    return (
      <div className="mb-4 rounded-lg border border-amber-300 bg-amber-50 px-3.5 py-2.5 text-[13px] text-amber-700 print:hidden dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-400">
        The API is older than this page: restart or redeploy it to see the data
        cleanup (including resolved items).
      </div>
    );
  // nothing flagged and nothing ever resolved: no panel at all
  if (review.length === 0 && resolved.length === 0) return null;
  // the last item to review was just resolved: follow it rather than show
  // an empty tab
  const shown: Tab = review.length === 0 ? "resolved" : tab;

  const safe = review.filter((s) => s.confidence === "high");
  const fixes = review.filter(hasFix).length;
  const rows = shown === "review" ? review : resolved;

  const statusTag = (x: CleanupSuggestion) =>
    shown === "review" ? (
      <span
        className={`mt-0.5 inline-block rounded px-1.5 text-[11px] font-semibold ${badge[x.confidence || ""]}`}
      >
        {badgeText[x.confidence || ""]}
      </span>
    ) : (
      <span className="text-[12px] text-neutral-500">
        resolved{x.resolved_at_hm ? ` at ${x.resolved_at_hm}` : ""}
      </span>
    );

  // apply / resolved / reopen for one item, or a whole batch at once
  const actions = (items: CleanupSuggestion[], key: string) => {
    const ids = items.map((x) => x.activity_id);
    if (shown === "resolved")
      return (
        <button
          onClick={() =>
            void run(`reopen:${key}`, async () => {
              for (const id of ids) await unresolveCleanup(compId, id);
            })
          }
          disabled={busy !== null}
          className="text-blue-600 disabled:opacity-50 dark:text-blue-400"
          title="put it back in review (logged)"
        >
          {busy === `reopen:${key}` ? "…" : "reopen"}
        </button>
      );
    return (
      <>
        {items.some(hasFix) && (
          <button
            onClick={() =>
              void run(`apply:${key}`, () => apply(items.filter(hasFix)))
            }
            disabled={busy !== null}
            className="font-semibold text-blue-600 disabled:opacity-50 dark:text-blue-400"
          >
            {busy === `apply:${key}`
              ? "applying…"
              : items.length > 1
                ? "apply round"
                : "apply"}
          </button>
        )}
        <button
          onClick={() =>
            void run(`resolve:${key}`, async () => {
              for (const id of ids) await resolveCleanup(compId, id);
            })
          }
          disabled={busy !== null}
          className="ml-2 text-neutral-500 disabled:opacity-50"
          title="keep the recorded times as they are; moves it to the Resolved tab (logged)"
        >
          {busy === `resolve:${key}` ? "…" : "resolved"}
        </button>
      </>
    );
  };

  // inBatch: a group under its round's header row, which carries the
  // explanation and the buttons; the row keeps only its own times and any
  // other issue of its own
  const row = (x: CleanupSuggestion, inBatch: boolean) => {
    const issues = inBatch
      ? x.issues.filter((i) => i.kind !== batchKind(x.batch ?? ""))
      : x.issues;
    return (
      <tr key={x.activity_id} className="align-top">
        <td className={`whitespace-nowrap px-2 py-2 ${inBatch ? "pl-5" : ""}`}>
          Day {x.day_number} · {x.scheduled_start_hm}
          <div className="text-neutral-500">{x.room}</div>
        </td>
        <td className="px-2 py-2">
          {x.name}
          {!inBatch && <div>{statusTag(x)}</div>}
        </td>
        <td className="whitespace-nowrap px-2 py-2 tabular-nums">
          <span className="text-neutral-500">
            {span(x.actual_start_hm, x.actual_end_hm)}
          </span>
          {hasFix(x) && (
            <>
              {" → "}
              <b>{span(x.suggested_start_hm, x.suggested_end_hm)}</b>
            </>
          )}
          <div className="text-neutral-500">
            planned {x.scheduled_start_hm}–{x.scheduled_end_hm}
          </div>
        </td>
        <td className="px-2 py-2 text-neutral-600 dark:text-neutral-400">
          {issues.length > 0
            ? issues.map((i, n) => <div key={n}>{i.message}</div>)
            : !inBatch && (
                <span className="text-neutral-400">no longer flagged</span>
              )}
        </td>
        <td className="whitespace-nowrap px-2 py-2 text-right">
          {!inBatch && actions([x], String(x.activity_id))}
        </td>
      </tr>
    );
  };

  const tabCls = (t: Tab) =>
    `-mb-px border-b-2 px-1 pb-1.5 text-[13px] ${
      shown === t
        ? "border-blue-600 font-semibold text-neutral-900 dark:border-blue-400 dark:text-neutral-100"
        : "border-transparent text-neutral-500"
    }`;

  return (
    <details
      id={CLEANUP_ID}
      open={open ?? review.length > 0}
      onToggle={(e) => setOpen(e.currentTarget.open)}
      className="mb-5 scroll-mt-28 rounded-xl border border-neutral-300 bg-white print:hidden dark:border-neutral-700 dark:bg-neutral-900"
    >
      <summary className="cursor-pointer px-4 py-3 text-sm font-semibold">
        Data cleanup
        <span className="ml-2 text-[12.5px] font-normal text-neutral-500">
          {review.length > 0
            ? `${fixes} suggested correction${fixes === 1 ? "" : "s"} · ${review.length - fixes} to check by hand`
            : "all reviewed ✓"}
          {resolved.length > 0 && ` · ${resolved.length} resolved`}
        </span>
        {review.length === 0 && !(open ?? false) && (
          <span className="ml-2 text-[12.5px] font-normal text-blue-600 dark:text-blue-400">
            show resolved ▸
          </span>
        )}
      </summary>
      <div className="border-t border-neutral-200 px-4 py-3 dark:border-neutral-800">
        <div
          role="tablist"
          className="mb-3 flex gap-4 border-b border-neutral-200 dark:border-neutral-800"
        >
          <button
            role="tab"
            aria-selected={shown === "review"}
            onClick={() => setTab("review")}
            disabled={review.length === 0}
            className={`${tabCls("review")} disabled:opacity-50`}
          >
            To review ({review.length})
          </button>
          <button
            role="tab"
            aria-selected={shown === "resolved"}
            onClick={() => setTab("resolved")}
            className={tabCls("resolved")}
          >
            Resolved ({resolved.length})
          </button>
        </div>

        <div className="mb-3 flex flex-wrap items-center gap-3 text-[12.5px] text-neutral-500">
          {shown === "review" ? (
            <span>
              Times the clicks can&apos;t explain. <b>fix</b>: an obvious
              operator mistake; <b>guess</b>: plausible, double-check it.
              Applying is logged as an adjust and can be changed again below;{" "}
              <b>resolved</b> keeps the recorded times and moves it to the
              Resolved tab.
            </span>
          ) : (
            <span>
              Items someone checked and kept as recorded, with why they were
              flagged. <b>reopen</b> puts one back in review.
            </span>
          )}
          <span className="flex-1" />
          {shown === "review" && safe.length > 0 && (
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
        {rows.length === 0 ? (
          <div className="py-2 text-[12.5px] text-neutral-500">
            Nothing resolved yet.
          </div>
        ) : (
          // its own scroll area: a long list mustn't push the report itself
          // screens down; a readable width that scrolls sideways on phones
          // rather than squeezing every column
          <div className="max-h-[60vh] overflow-auto">
            <table className="w-full min-w-[52rem] border-collapse text-[13px]">
              <thead className="[&_th]:sticky [&_th]:top-0 [&_th]:z-10 [&_th]:bg-white dark:[&_th]:bg-neutral-900">
                <tr className="border-b border-neutral-200 text-[11px] uppercase tracking-wide text-neutral-400 dark:border-neutral-800">
                  <th className="px-2 py-1.5 text-left font-semibold">When</th>
                  <th className="px-2 py-1.5 text-left font-semibold">
                    Activity
                  </th>
                  <th className="px-2 py-1.5 text-left font-semibold">
                    {shown === "review" ? "Recorded → suggested" : "Recorded"}
                  </th>
                  <th className="px-2 py-1.5 text-left font-semibold">Why</th>
                  <th />
                </tr>
              </thead>
              <tbody className="divide-y divide-neutral-200 dark:divide-neutral-800">
                {entriesOf(rows).map((e) =>
                  e.batch ? (
                    <Fragment key={e.batch}>
                      <tr className="align-top bg-neutral-50 dark:bg-neutral-800/40">
                        <td colSpan={3} className="px-2 py-2">
                          <span className="font-semibold">
                            {roundName(e.items[0])}
                          </span>
                          <span className="ml-1.5 text-neutral-500">
                            ·{" "}
                            {[...new Set(e.items.map((x) => x.room))].join(
                              ", ",
                            )}{" "}
                            ·{" "}
                            {batchKind(e.batch) === "desync"
                              ? "parallel groups, should have started together"
                              : `${e.items.length} groups re-timed together`}
                          </span>
                          <div>{statusTag(e.items[0])}</div>
                        </td>
                        <td className="px-2 py-2 text-neutral-600 dark:text-neutral-400">
                          {batchMessage(e.batch, e.items)}
                        </td>
                        <td className="whitespace-nowrap px-2 py-2 text-right">
                          {actions(e.items, e.batch)}
                        </td>
                      </tr>
                      {e.items.map((x) => row(x, true))}
                    </Fragment>
                  ) : (
                    row(e.items[0], false)
                  ),
                )}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </details>
  );
}
