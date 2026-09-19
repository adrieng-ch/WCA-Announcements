"use client";

import Link from "next/link";
import { useLiveState } from "@/lib/useLiveState";

export function StageList({ compId }: { compId: string }) {
  const { state, status } = useLiveState(compId);
  const rooms = state?.rooms ?? [];

  return (
    <main className="mx-auto max-w-2xl px-5 py-16">
      {status !== "live" && (
        <div className="mb-4 rounded-lg bg-amber-100 px-3 py-1.5 text-xs text-amber-900 dark:bg-amber-950/50 dark:text-amber-200">
          Reconnecting to the live feed…
        </div>
      )}
      <h1 className="text-xl font-bold">
        {state?.competition_id ?? compId}
      </h1>
      <p className="mt-1 text-sm text-neutral-500">
        {rooms.length
          ? `${rooms.length} stages · times in ${state?.timezone ?? "venue time"}`
          : "No competition loaded yet."}
      </p>

      <div className="mt-6 space-y-2.5">
        {rooms.map((r) => {
          const live = r.current && r.current.actual_start;
          const total = r.counts.done + r.counts.pending + (r.current ? 1 : 0);
          const nowLabel = r.current
            ? r.current.group_label
              ? r.current.round_name
              : r.current.name
            : r.counts.pending === 0 && r.counts.done > 0
              ? "finished for the day"
              : "not started";
          return (
            <Link
              key={r.room_id}
              href={`/${compId}/display/${r.room_id}`}
              className="flex items-center justify-between gap-3 rounded-xl border border-neutral-300 bg-white px-4 py-3.5 transition-colors hover:border-blue-500 dark:border-neutral-700 dark:bg-neutral-900"
            >
              <span>
                <strong className="font-semibold">{r.room_name}</strong>
                <br />
                <span
                  className={`text-xs ${live ? "text-emerald-600 dark:text-emerald-400" : "text-neutral-500"}`}
                >
                  now: {nowLabel}
                </span>
              </span>
              <span className="tabular-nums text-xs text-neutral-500">
                {r.counts.done} / {total}
              </span>
            </Link>
          );
        })}
      </div>

      <div className="mt-6 flex gap-4 text-sm">
        <Link
          href={`/${compId}/admin`}
          className="text-blue-600 dark:text-blue-400"
        >
          Organizer console →
        </Link>
        <Link href="/" className="text-blue-600 dark:text-blue-400">
          Change competition
        </Link>
      </div>
    </main>
  );
}
