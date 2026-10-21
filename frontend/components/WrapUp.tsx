"use client";

import { useEffect, useState } from "react";
import { adjustTimes, getCleanup } from "@/lib/api";
import type { Cleanup, NonSimultaneousStart } from "@/lib/types";

// The report's post-competition checklist, once every round has run: what's
// left between the raw clicks and a report worth handing in, in order. Each
// step counts what remains and either does it (apply the obvious fixes) or
// takes you to where it's done (the cleanup panel, the non-simultaneous
// starts). Shown instead of the progress bar, which is 100% by then.

export const CLEANUP_ID = "cleanup";
export const NON_SIMULTANEOUS_ID = "non-simultaneous";

/** scroll to a section; opens it first if it's a collapsed <details> */
function goTo(id: string) {
  const el = document.getElementById(id);
  if (!el) return;
  if (el instanceof HTMLDetailsElement) el.open = true;
  el.scrollIntoView({ behavior: "smooth", block: "start" });
}

export function WrapUp({
  compId,
  rev,
  slots,
  onApplied,
}: {
  compId: string;
  /** bumps whenever the report reloads */
  rev: number;
  slots: NonSimultaneousStart[];
  onApplied: () => Promise<void> | void;
}) {
  const [cleanup, setCleanup] = useState<Cleanup | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");

  useEffect(() => {
    getCleanup(compId)
      .then(setCleanup)
      .catch(() => {});
  }, [compId, rev]);

  const items = cleanup?.suggestions ?? [];
  const fixes = items.filter((s) => s.confidence === "high");
  const toReview = items.length - fixes.length;
  const unexplained = slots.filter((sl) => !sl.stages.some((st) => st.note));

  const applyFixes = async () => {
    setBusy(true);
    setErr("");
    try {
      for (const s of fixes)
        await adjustTimes(
          compId,
          s.activity_id,
          s.suggested_start_utc,
          s.suggested_end_utc,
        );
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
      await onApplied();
    }
  };

  const steps: {
    title: string;
    detail: string;
    done: boolean;
    action?: React.ReactNode;
  }[] = [
    {
      title: "Apply the obvious fixes",
      detail: fixes.length
        ? `${fixes.length} clear operator mistake${fixes.length === 1 ? "" : "s"} (late or skipped clicks, rounds left running over lunch)`
        : "none left",
      done: cleanup !== null && fixes.length === 0,
      action: fixes.length > 0 && (
        <button
          onClick={() => void applyFixes()}
          disabled={busy}
          className="rounded-lg bg-blue-600 px-3 py-1.5 text-sm font-semibold text-white disabled:opacity-50"
        >
          {busy ? "Applying…" : `Apply all ${fixes.length}`}
        </button>
      ),
    },
    {
      title: "Review the rest",
      detail: toReview
        ? `${toReview} guess${toReview === 1 ? "" : "es"} or item${toReview === 1 ? "" : "s"} to check by hand: apply, adjust, or mark resolved`
        : "nothing left to review",
      done: cleanup !== null && toReview === 0,
      action: toReview > 0 && (
        <button
          onClick={() => goTo(CLEANUP_ID)}
          className="rounded-lg border border-neutral-300 px-3 py-1.5 text-sm text-blue-600 dark:border-neutral-700 dark:text-blue-400"
        >
          Review ↓
        </button>
      ),
    },
    {
      title: "Explain non-simultaneous starts",
      detail: slots.length
        ? unexplained.length
          ? `${unexplained.length} of ${slots.length} without a note, for the delegate report`
          : `all ${slots.length} have a note`
        : "every split round started together",
      done: unexplained.length === 0,
      action: unexplained.length > 0 && (
        <button
          onClick={() => goTo(NON_SIMULTANEOUS_ID)}
          className="rounded-lg border border-neutral-300 px-3 py-1.5 text-sm text-blue-600 dark:border-neutral-700 dark:text-blue-400"
        >
          Add notes ↓
        </button>
      ),
    },
    {
      title: "Make the report",
      detail: "save it as a PDF, or download the CSV",
      done: false,
      action: (
        <span className="flex gap-2">
          <button
            onClick={() => window.print()}
            className="rounded-lg bg-blue-600 px-3 py-1.5 text-sm font-semibold text-white"
          >
            Print / PDF
          </button>
          <a
            href={`/api/competitions/${compId}/report.csv`}
            className="rounded-lg border border-neutral-300 px-3 py-1.5 text-sm text-blue-600 dark:border-neutral-700 dark:text-blue-400"
          >
            CSV
          </a>
        </span>
      ),
    },
  ];
  const current = steps.findIndex((s) => !s.done);

  return (
    <section className="mb-5 rounded-xl border border-emerald-300 bg-white p-4 print:hidden dark:border-emerald-900 dark:bg-neutral-900">
      <h2 className="text-sm font-semibold">✓ Competition finished: wrap up</h2>
      <p className="mb-3 text-[12.5px] text-neutral-500">
        Tidy the recorded times, then make the report.
      </p>
      <ol className="flex flex-col gap-2">
        {steps.map((st, i) => (
          <li
            key={st.title}
            className={`flex flex-wrap items-center gap-x-3 gap-y-1.5 rounded-lg px-3 py-2 ${
              i === current
                ? "bg-blue-50 dark:bg-blue-950/30"
                : st.done
                  ? "opacity-60"
                  : ""
            }`}
          >
            <span
              className={`flex h-6 w-6 shrink-0 items-center justify-center rounded-full text-xs font-semibold ${
                st.done
                  ? "bg-emerald-600 text-white"
                  : i === current
                    ? "bg-blue-600 text-white"
                    : "bg-neutral-200 text-neutral-600 dark:bg-neutral-800 dark:text-neutral-300"
              }`}
            >
              {st.done ? "✓" : i + 1}
            </span>
            <span className="min-w-0 flex-1 basis-56 text-sm">
              <b>{st.title}</b>
              <span className="block text-[12.5px] text-neutral-500">
                {st.detail}
              </span>
            </span>
            {!st.done && st.action}
          </li>
        ))}
      </ol>
      {err && <div className="mt-2 text-[12.5px] text-red-600">{err}</div>}
    </section>
  );
}
