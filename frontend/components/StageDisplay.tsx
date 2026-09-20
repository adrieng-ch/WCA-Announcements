"use client";

import { useEffect, useState } from "react";
import { useLiveState } from "@/lib/useLiveState";
import {
  fmtDay,
  fmtHM,
  human,
  localDateKey,
  minsSince,
  nowClock,
  soon,
  startedLateMin,
} from "@/lib/format";
import type { Assignments as AssignmentData } from "@/lib/types";
import { FMC_TIMER_MIN, useCountdown } from "@/lib/useCountdown";

// TV / projector view for one stage. Dark, large type, one accent.
export function StageDisplay({
  compId,
  roomId,
}: {
  compId: string;
  roomId: number;
}) {
  const { state, status } = useLiveState(compId);
  const tz = state?.timezone ?? "UTC";
  const room = state?.rooms.find((r) => r.room_id === roomId);

  const [clock, setClock] = useState(() => nowClock(tz));
  useEffect(() => {
    const t = setInterval(
      () => setClock(nowClock(state?.timezone ?? "UTC")),
      15000,
    );
    return () => clearInterval(t);
  }, [state?.timezone]);

  // Name the browser tab so an operator running several TV feeds can tell them apart.
  useEffect(() => {
    if (room?.room_name)
      document.title = `${room.room_name} · ${state?.competition_id ?? "WCA"}`;
  }, [room?.room_name, state?.competition_id]);

  const timer = useCountdown(
    room?.current?.timer_started_at ?? null,
    FMC_TIMER_MIN,
  );

  const chip =
    "rounded-full border border-neutral-700 bg-neutral-900 px-4 py-1.5 text-[clamp(15px,1.6vw,22px)] font-medium text-neutral-200 whitespace-nowrap";

  let now: React.ReactNode = "·";
  const chips: React.ReactNode[] = [];
  let bar: { pct: number; over: boolean } | null = null;

  if (room?.current) {
    const a = room.current;
    now = a.group_label ? a.round_name : a.name;
    if (a.group_label)
      chips.push(
        <span key="g" className={chip}>
          {a.group_label}
        </span>,
      );
    for (const o of room.concurrent_others) {
      chips.push(
        <span key={`co-${o.activity_id}`} className={chip}>
          {o.name} until {fmtHM(o.expected_end, tz)}
        </span>,
      );
    }
    if (a.actual_start) {
      chips.push(
        <span key="run" className={chip}>
          Running {human(minsSince(a.actual_start))}
        </span>,
      );
      const late = startedLateMin(a);
      if (Math.abs(late) <= 180) {
        if (late >= 1.5)
          chips.push(
            <span key="l" className={`${chip} text-amber-400 border-amber-900`}>
              Started {human(late)} late
            </span>,
          );
        else if (late <= -1.5)
          chips.push(
            <span
              key="e"
              className={`${chip} text-emerald-400 border-emerald-900`}
            >
              Started {human(late)} early
            </span>,
          );
        else
          chips.push(
            <span
              key="o"
              className={`${chip} text-emerald-400 border-emerald-900`}
            >
              Started on time
            </span>,
          );
      }
      const planned =
        (new Date(a.scheduled_end).getTime() -
          new Date(a.scheduled_start).getTime()) /
        60000;
      const pct =
        planned > 0
          ? Math.min(140, (minsSince(a.actual_start) / planned) * 100)
          : 0;
      bar = { pct: Math.min(100, pct), over: pct > 100 };
    } else {
      chips.push(
        <span key="s" className={chip}>
          Scheduled {fmtHM(a.scheduled_start, tz)}
        </span>,
      );
      chips.push(
        <span key="ns" className={`${chip} text-amber-400 border-amber-900`}>
          not marked started
        </span>,
      );
    }
  } else if (room) {
    // A genuine break (lunch, checkin, ...) always wins -- it's more
    // specific than any day-transition framing, and "today" trivially
    // satisfies the day check below any time the next round is later the
    // SAME day, which a same-day lunch always is.
    //
    // Otherwise, the wall clock reaching the next round's calendar date
    // wins over "Day N ended" -- ticks forward with `clock` above, no
    // interaction needed, so an overnight TV feed flips on its own at
    // midnight. Gated on actually starting a day (ended, or nothing run
    // yet here at all), not just "next round happens to be today or later".
    const nextRound = room.next_up[0];
    const startingDay = room.day_ended || room.counts.done === 0;
    const newDayHasArrived =
      startingDay &&
      Boolean(nextRound) &&
      Boolean(room.next_day_number) &&
      localDateKey(new Date().toISOString(), tz) >=
        localDateKey(nextRound.scheduled_start, tz);
    now = room.next_other
      ? room.next_other.name
      : newDayHasArrived
        ? `Start of Day ${room.next_day_number}`
        : room.day_ended
          ? `Day ${room.ended_day_number ?? ""} ended`.trim()
          : room.counts.pending
            ? "Waiting to begin"
            : "Day complete";
  } else if (!state) {
    now = "Connecting…";
  } else if (state.rooms.length === 0) {
    now = "Waiting for a competition";
  } else {
    now = "Unknown stage";
  }

  const ss = room?.sibling_status;
  let footer: { text: string; cls: string } | null = null;
  if (ss?.waiting_on?.length) {
    footer = {
      text: `⏳ Not yet in sync with ${ss.waiting_on.join(", ")}: this round should start on every stage together.`,
      cls: "text-amber-400",
    };
  } else if (ss && !ss.solo && ss.in_sync && ss.basis === "current") {
    footer = {
      text: `✓ In sync with the other stage${ss.siblings.length > 1 ? "s" : ""}`,
      cls: "text-emerald-400",
    };
  }

  // A running (or just-expired) countdown takes over the whole screen --
  // nothing else on a TV competing for attention while FMC writing time is live.
  if (timer) {
    return (
      <div className="relative flex h-screen flex-col items-center justify-center gap-[3vh] overflow-hidden bg-neutral-950 px-[6vw] text-center text-neutral-50">
        {status === "reconnecting" && (
          <div className="absolute inset-x-0 top-0 z-20 bg-amber-500 py-1.5 text-center text-[clamp(14px,1.4vw,20px)] font-semibold text-neutral-950">
            Reconnecting to the live feed: this board may be out of date
          </div>
        )}
        <div className="absolute left-[4vw] top-[3vh] text-[clamp(16px,1.8vw,26px)] font-bold tracking-tight text-neutral-500">
          {room?.room_name ?? "·"}
        </div>
        <div>
          <div className="text-[clamp(22px,3.4vw,42px)] font-bold leading-tight">
            {now}
          </div>
          {room?.current?.group_label && (
            <div className="mt-2 text-[1.1em] text-neutral-400">
              {room.current.group_label}
            </div>
          )}
        </div>
        <div
          className={`text-[clamp(96px,20vw,260px)] font-extrabold leading-none tabular-nums ${
            timer.expired ? "animate-pulse text-red-500" : ""
          }`}
        >
          {timer.expired ? "Time's up" : timer.text}
        </div>
      </div>
    );
  }

  return (
    <div className="relative grid h-screen grid-rows-[auto_1fr_auto] overflow-hidden bg-neutral-950 text-neutral-50">
      {status === "reconnecting" && (
        <div className="absolute inset-x-0 top-0 z-20 bg-amber-500 py-1.5 text-center text-[clamp(14px,1.4vw,20px)] font-semibold text-neutral-950">
          Reconnecting to the live feed: this board may be out of date
        </div>
      )}
      <header className="flex items-center justify-between border-b border-neutral-800 px-[4vw] py-[2.4vh]">
        <span className="text-[clamp(22px,2.6vw,38px)] font-bold tracking-tight">
          {room?.room_name ?? "·"}
        </span>
        <span className="flex items-center gap-3 text-[clamp(16px,1.8vw,26px)] tabular-nums text-neutral-300">
          {clock}
          <span
            className={`h-3 w-3 rounded-full ${status === "live" ? "bg-emerald-500" : "bg-red-500"}`}
            title="live connection"
          />
        </span>
      </header>

      <main className="flex w-full flex-col justify-center gap-[5vh] self-center overflow-y-auto px-[6vw] py-[3vh]">
        <section>
          <div className="mb-2 text-[clamp(13px,1vw,17px)] uppercase tracking-[0.25em] text-neutral-500">
            {room?.current?.is_round ? "On stage now" : "Now"}
          </div>
          <div
            className={`text-[clamp(32px,6.4vw,88px)] font-extrabold leading-[1.04] ${room?.current ? "" : "text-neutral-600 font-semibold"}`}
          >
            {now}
          </div>
          {chips.length > 0 && (
            <div className="mt-4 flex flex-wrap gap-3">{chips}</div>
          )}
          {bar && (
            <div className="mt-4 h-2 max-w-[min(70vw,900px)] overflow-hidden rounded bg-neutral-800">
              <div
                className={`h-full transition-[width] duration-500 ${bar.over ? "bg-amber-400" : "bg-blue-500"}`}
                style={{ width: `${bar.pct}%` }}
              />
            </div>
          )}
        </section>

        <Assignments a={room?.assignments ?? null} />

        <section>
          <div className="mb-2 text-[clamp(13px,1vw,17px)] uppercase tracking-[0.25em] text-neutral-500">
            Coming up
          </div>
          <ul>
            {room?.next_other && (
              <li className="flex items-baseline gap-6 border-t border-neutral-800 py-3 text-[clamp(17px,1.7vw,24px)] italic text-neutral-300">
                <span className="min-w-[5.2em] tabular-nums text-neutral-400">
                  {fmtHM(room.next_other.expected_start, tz)}
                </span>
                <span>{room.next_other.name}</span>
                {room.next_other.drift_min !== 0 && (
                  <span className="ml-auto text-[0.75em] text-neutral-500">
                    {room.next_other.drift_min > 0
                      ? "running late"
                      : "running early"}
                  </span>
                )}
              </li>
            )}
            {(room?.next_up ?? []).length === 0 && !room?.next_other && (
              <li className="border-t border-neutral-800 py-3 text-[clamp(17px,1.7vw,24px)] text-neutral-500">
                Nothing scheduled after this.
              </li>
            )}
            {room?.next_up.map((a, i) => {
              const rel = i === 0 ? soon(a.scheduled_start, 720) : "";
              return (
                <li
                  key={a.activity_id}
                  className={`flex items-baseline gap-6 border-t border-neutral-800 py-3 ${i === 0 ? "text-[clamp(22px,2.3vw,32px)] font-semibold text-neutral-50" : "text-[clamp(17px,1.7vw,24px)] text-neutral-300"}`}
                >
                  <span className="min-w-[5.2em] tabular-nums text-neutral-400">
                    <span className="mr-1.5 text-[0.7em] uppercase tracking-wider opacity-70">
                      {fmtDay(a.scheduled_start, tz)}
                    </span>
                    {fmtHM(a.scheduled_start, tz)}
                  </span>
                  <span>{a.name}</span>
                  {rel && (
                    <span
                      className={`ml-auto text-[0.7em] ${rel.includes("late") ? "text-amber-400" : "text-neutral-500"}`}
                    >
                      {rel}
                    </span>
                  )}
                </li>
              );
            })}
          </ul>
        </section>
      </main>

      <footer
        className={`flex min-h-[3.2em] items-center border-t border-neutral-800 px-[4vw] py-[2.4vh] text-[clamp(16px,1.6vw,22px)] font-medium ${footer?.cls ?? "text-neutral-600"}`}
      >
        {footer?.text ?? ""}
      </footer>
    </div>
  );
}

// Scramble/run crew for the current group -- deliberately NOT the
// competitor list (that's not wanted on this view). Judges are dropped
// server-side. Renders nothing when the current activity carries no
// assignments (round-granularity schedules).
function Assignments({ a }: { a: AssignmentData | null }) {
  if (!a) return null;
  const { scramblers, runners } = a;
  if (scramblers.length + runners.length === 0) return null;

  const crew = (label: string, people: { name: string }[]) =>
    people.length === 0 ? null : (
      <span>
        <span className="mr-2 text-[0.75em] uppercase tracking-[0.2em] text-neutral-500">
          {label}
        </span>
        {people.map((p) => p.name).join(" · ")}
      </span>
    );

  return (
    <section>
      <div className="flex flex-wrap gap-x-10 gap-y-1 text-[clamp(14px,1.3vw,19px)] text-neutral-400">
        {crew("Scrambling", scramblers)}
        {crew("Running", runners)}
      </div>
    </section>
  );
}
