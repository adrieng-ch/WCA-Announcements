"use client";

import Link from "next/link";
import { useCallback, useEffect, useRef, useState } from "react";
import { roomAction } from "@/lib/api";
import { fmtDay, fmtHM, human, minsFromNow, minsSince, nowClock, startedLateMin } from "@/lib/format";
import type { RoomView } from "@/lib/types";
import { useLiveState } from "@/lib/useLiveState";

function urgency(r: RoomView): "" | "warn" | "urgent" {
  const ss = r.sibling_status;
  if (ss?.waiting_on?.length) return "urgent";
  if (!r.next_up.length) return "";
  const m = minsFromNow(r.next_up[0].scheduled_start);
  if (m > 0 || Math.abs(m) > 720) return "";
  const over = -m;
  if (over > 30) return "urgent";
  if (over > 5) return "warn";
  return "";
}

const railClass = { "": "border-l-neutral-300 dark:border-l-neutral-700", warn: "border-l-amber-500", urgent: "border-l-red-500" };

function Card({ r, tz }: { r: RoomView; tz: string }) {
  const [armed, setArmed] = useState(false);
  const [err, setErr] = useState("");
  const armTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(armTimer.current), []);

  const total = r.counts.done + r.counts.pending + (r.current ? 1 : 0);
  const pct = total ? ((r.counts.done + (r.current ? 0.5 : 0)) / total) * 100 : 0;
  const endOfDay = !r.next_up.length && r.current;

  const doAction = useCallback(
    async (action: "advance" | "finish" | "revert") => {
      setErr("");
      setArmed(false);
      try {
        await roomAction(r.room_id, action);
      } catch (e) {
        setErr(e instanceof Error ? e.message : String(e));
      }
    },
    [r.room_id],
  );

  const revertClick = () => {
    if (!armed) {
      setArmed(true);
      armTimer.current = setTimeout(() => setArmed(false), 3000);
      return;
    }
    void doAction("revert");
  };

  // NOW line
  let nowNode: React.ReactNode = <span className="font-normal text-neutral-400">— not started —</span>;
  if (r.current) {
    const a = r.current;
    const name = a.group_label ? a.round_name : a.name;
    const grp = a.group_label ? <Tag>{a.group_label}</Tag> : null;
    if (!a.actual_start) {
      nowNode = (
        <>
          <span className="font-semibold">{name}</span> {grp} <span className="text-neutral-500">not marked started</span>
        </>
      );
    } else {
      const late = startedLateMin(a);
      let tag: React.ReactNode = null;
      if (Math.abs(late) <= 180) {
        if (late >= 1.5) tag = <Tag tone="warn">{human(late)} late</Tag>;
        else if (late <= -1.5) tag = <Tag tone="ok">{human(late)} early</Tag>;
      }
      nowNode = (
        <>
          <span className="font-semibold">{name}</span> {grp}
          {tag}
          <div className="text-[12.5px] text-neutral-500">
            started {fmtHM(a.actual_start, tz)} · running {human(minsSince(a.actual_start))}
          </div>
        </>
      );
    }
  }

  // NEXT line
  let nextNode: React.ReactNode = <span className="font-normal text-neutral-400">— nothing left —</span>;
  if (r.next_up.length) {
    const a = r.next_up[0];
    const m = minsFromNow(a.scheduled_start);
    const over = m < 0 && Math.abs(m) <= 720;
    nextNode = (
      <>
        <span className="font-semibold">{a.name}</span>{" "}
        {over ? (
          <Tag tone="warn">{human(m)} overdue</Tag>
        ) : (
          <span className="text-[12.5px] text-neutral-500">
            {fmtDay(a.scheduled_start, tz)} {fmtHM(a.scheduled_start, tz)}
            {Math.abs(m) <= 720 ? ` · in ${human(m)}` : ""}
          </span>
        )}
        {r.next_up[1] && <div className="text-[12.5px] text-neutral-500">then {r.next_up[1].name}</div>}
      </>
    );
  }

  const ss = r.sibling_status;
  let sync: React.ReactNode = <span>&nbsp;</span>;
  if (ss?.waiting_on?.length) sync = <span className="text-amber-600 dark:text-amber-500">⏳ waiting on {ss.waiting_on.join(", ")} to reach this round</span>;
  else if (ss && !ss.solo && ss.in_sync && ss.basis === "current")
    sync = <span className="text-emerald-600 dark:text-emerald-500">✓ in sync with the other stage{ss.siblings.length > 1 ? "s" : ""}</span>;

  return (
    <div className={`flex flex-col gap-2.5 rounded-xl border border-neutral-300 border-l-4 bg-white p-4 dark:border-neutral-700 dark:bg-neutral-900 ${railClass[urgency(r)]}`}>
      <h2 className="flex items-baseline justify-between gap-2.5 text-[15px] font-semibold">
        <span>{r.room_name}</span>
        <span className="whitespace-nowrap text-xs font-normal text-neutral-400">
          {r.counts.done} / {total} done
        </span>
      </h2>
      <div className="h-1 overflow-hidden rounded bg-neutral-200 dark:bg-neutral-800">
        <div className="h-full bg-blue-500 transition-[width] duration-500" style={{ width: `${pct}%` }} />
      </div>
      <Row k="Now">{nowNode}</Row>
      <Row k="Next">{nextNode}</Row>
      <div className="min-h-[1.25em] text-[12.5px]">{sync}</div>
      <div className="mt-1 flex gap-2">
        <button
          onClick={() => void doAction(endOfDay ? "finish" : "advance")}
          disabled={!r.next_up.length && !endOfDay}
          className={`flex-1 rounded-lg px-3 py-2 text-sm font-semibold text-white disabled:opacity-40 ${endOfDay ? "bg-emerald-600" : "bg-blue-600"}`}
        >
          {endOfDay ? "Finish stage ✓" : "Advance ▶"}
        </button>
        <button
          onClick={revertClick}
          disabled={!r.can_revert}
          className={`rounded-lg border px-3 py-2 text-sm font-semibold disabled:opacity-40 ${
            armed
              ? "border-red-400 bg-red-50 text-red-700 dark:bg-red-950/40 dark:text-red-400"
              : "border-neutral-300 text-neutral-600 dark:border-neutral-600 dark:text-neutral-300"
          }`}
        >
          {armed ? "Confirm undo" : "Revert ↺"}
        </button>
      </div>
      {err && <div className="text-xs text-red-600">{err}</div>}
    </div>
  );
}

function Row({ k, children }: { k: string; children: React.ReactNode }) {
  return (
    <div className="grid grid-cols-[44px_1fr] items-baseline gap-2.5 text-[13.5px]">
      <div className="pt-px text-[10.5px] uppercase tracking-wider text-neutral-400">{k}</div>
      <div>{children}</div>
    </div>
  );
}

function Tag({ children, tone }: { children: React.ReactNode; tone?: "warn" | "ok" }) {
  const cls =
    tone === "warn"
      ? "text-amber-700 border-amber-300 bg-amber-50 dark:text-amber-400 dark:border-amber-800 dark:bg-amber-950/40"
      : tone === "ok"
        ? "text-emerald-700 border-transparent"
        : "border-neutral-300 dark:border-neutral-600";
  return <span className={`ml-1.5 inline-block rounded-full border px-2 py-[1px] text-[11px] font-semibold ${cls}`}>{children}</span>;
}

export function AdminConsole() {
  const { state, status } = useLiveState();
  const tz = state?.timezone ?? "UTC";
  const [clock, setClock] = useState(() => nowClock(tz));
  useEffect(() => {
    const t = setInterval(() => setClock(nowClock(state?.timezone ?? "UTC")), 15000);
    return () => clearInterval(t);
  }, [state?.timezone]);

  return (
    <div>
      <header className="sticky top-0 z-10 flex flex-wrap items-center gap-4 border-b border-neutral-300 bg-white px-5 py-3 dark:border-neutral-700 dark:bg-neutral-900">
        <h1 className="text-[15px] font-semibold">{(state?.competition_id ?? "Organizer") + " — organizer console"}</h1>
        <span className="flex-1" />
        <span className="tabular-nums text-sm text-neutral-500">{clock}</span>
        <span className={`inline-flex items-center gap-1.5 text-xs ${status === "live" ? "text-emerald-600" : "text-red-600"}`}>
          <span className={`h-1.5 w-1.5 rounded-full ${status === "live" ? "bg-emerald-500" : "bg-red-500"}`} />
          live
        </span>
        <Link href="/report" className="text-sm text-blue-600 dark:text-blue-400">
          Report
        </Link>
        <Link href="/setup" className="text-sm text-blue-600 dark:text-blue-400">
          Change competition
        </Link>
      </header>

      {state?.schedule_errors && state.schedule_errors.length > 0 && (
        <div className="mx-5 mt-4 rounded-xl border border-red-300 bg-red-50 p-3.5 text-[13px] leading-relaxed text-red-800 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
          <b className="mb-1 block">⚠ Pre-competition schedule gate — {state.schedule_errors.length} unresolved</b>
          {state.schedule_errors.map((e, i) => (
            <div key={i}>
              {e.round_code} starts {e.local_start} in {e.rooms.join(", ")}
            </div>
          ))}
          <span className="text-neutral-500">
            Split-stage rounds must start simultaneously. Fix the source schedule or accept this before going live — nothing
            downstream will catch it.
          </span>
        </div>
      )}

      <main className="grid gap-4 p-5 [grid-template-columns:repeat(auto-fill,minmax(320px,1fr))]">
        {(state?.rooms ?? []).length === 0 && (
          <div className="rounded-xl border border-neutral-300 bg-white p-4 text-sm text-neutral-500 dark:border-neutral-700 dark:bg-neutral-900">
            No competition loaded.{" "}
            <Link href="/setup" className="text-blue-600 dark:text-blue-400">
              Choose one →
            </Link>
          </div>
        )}
        {state?.rooms.map((r) => (
          <Card key={r.room_id} r={r} tz={tz} />
        ))}
      </main>
    </div>
  );
}
