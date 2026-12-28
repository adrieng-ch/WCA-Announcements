"use client";

import Link from "next/link";
import { useCallback, useEffect, useRef, useState } from "react";
import {
  adjustDayMark,
  adjustTimes,
  ApiError,
  getCompetitionSession,
  reconcile,
  pushWCIF,
  roomAction,
} from "@/lib/api";
import {
  fmtDay,
  fmtHM,
  fromDatetimeLocal,
  human,
  localDateKey,
  minsFromNow,
  minsSince,
  nowClock,
  startedLateMin,
  toDatetimeLocal,
} from "@/lib/format";
import { AppBar } from "@/components/AppBar";
import { ConsoleSettingsMenu } from "@/components/ConsoleSettingsMenu";
import { StageNotes } from "@/components/StageNotes";
import {
  beep,
  useConsoleSettings,
  type ConsoleSettings,
} from "@/lib/consoleSettings";
import type { CompetitionSession, RoomView } from "@/lib/types";
import { FMC_TIMER_MIN, useCountdown } from "@/lib/useCountdown";
import { useLiveState } from "@/lib/useLiveState";

function urgency(r: RoomView): "" | "warn" | "urgent" {
  const ss = r.sibling_status;
  if (
    ss?.waiting_on?.length ||
    ss?.started_without_us?.length ||
    ss?.next_started
  )
    return "urgent";
  // another stage started the group this one is about to start
  if (r.parallel_started) return "urgent";
  if (!r.next_up.length) return "";
  const m = minsFromNow(r.next_up[0].scheduled_start);
  if (m > 0 || Math.abs(m) > 720) return "";
  const over = -m;
  if (over > 30) return "urgent";
  if (over > 5) return "warn";
  return "";
}

const railClass = {
  "": "border-l-neutral-300 dark:border-l-neutral-700",
  warn: "border-l-amber-500",
  urgent: "border-l-red-500",
};

const Card = function Card({
  compId,
  r,
  tz,
  cardRef,
  readOnly,
  settings,
}: {
  compId: string;
  r: RoomView;
  tz: string;
  cardRef?: (el: HTMLDivElement | null) => void;
  readOnly?: boolean;
  settings?: Pick<ConsoleSettings, "large" | "compact" | "sound">;
}) {
  const compact = !!settings?.compact;
  // primary buttons: thumb-sized on a tablet in "large" mode
  const btnSize = settings?.large ? "py-6 text-xl" : "py-3 text-sm sm:py-2.5";
  const [armed, setArmed] = useState(false);
  const [err, setErr] = useState("");
  const [pending, setPending] = useState<
    "advance" | "finish" | "revert" | null
  >(null);
  const [editStart, setEditStart] = useState<string | null>(null); // datetime-local string while adjusting
  const [editDayMark, setEditDayMark] = useState<string | null>(null);
  const armTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(armTimer.current), []);

  const cur = r.current;
  const saveStart = useCallback(async () => {
    if (!cur || editStart == null) return;
    setErr("");
    try {
      await adjustTimes(
        compId,
        cur.activity_id,
        fromDatetimeLocal(editStart),
        null,
      );
      setEditStart(null);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  }, [compId, cur, editStart]);

  const saveDayMark = useCallback(async () => {
    if (editDayMark == null) return;
    setErr("");
    try {
      await adjustDayMark(compId, r.room_id, fromDatetimeLocal(editDayMark));
      setEditDayMark(null);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  }, [compId, r.room_id, editDayMark]);

  const total = r.counts.done + r.counts.pending + (r.current ? 1 : 0);
  const pct = total
    ? ((r.counts.done + (r.current ? 0.5 : 0)) / total) * 100
    : 0;
  const nextRound = r.next_up[0];
  const endOfDay = !r.next_up.length && r.current; // nothing left at all for this room
  // Something (lunch, checkin, ... or just a new day) comes before the next
  // round -- Finish (not Advance) so the room goes idle with its own real
  // end-timestamp instead of jumping straight into the next round and
  // stamping both events with the same click. Advance later gives that next
  // round its own real start-timestamp, whenever it actually happens.
  const hasBreak = Boolean(
    !endOfDay &&
    r.current &&
    (r.next_other ||
      (nextRound &&
        localDateKey(r.current.scheduled_start, tz) !==
          localDateKey(nextRound.scheduled_start, tz))),
  );
  const expected = r.current?.activity_id ?? 0;
  const isFMC = r.current?.activity_code.startsWith("333fm") ?? false;
  const timer = useCountdown(
    r.current?.timer_started_at ?? null,
    FMC_TIMER_MIN,
  );
  const [timerPending, setTimerPending] = useState(false);
  const doTimer = useCallback(
    async (action: "timer_start" | "timer_clear" | "timer_resume") => {
      setErr("");
      setTimerPending(true);
      try {
        await roomAction(compId, r.room_id, action, expected);
      } catch (e) {
        setErr(e instanceof Error ? e.message : String(e));
      } finally {
        setTimerPending(false);
      }
    },
    [compId, r.room_id, expected],
  );

  const doAction = useCallback(
    async (action: "advance" | "finish" | "revert") => {
      setErr("");
      setArmed(false);
      setPending(action);
      try {
        await roomAction(compId, r.room_id, action, expected);
        if (settings?.sound) beep("ok");
      } catch (e) {
        if (settings?.sound) beep("alert");
        if (
          e instanceof ApiError &&
          e.status === 409 &&
          /another device/i.test(e.message)
        ) {
          setErr("Another device just changed this stage, view refreshed.");
        } else {
          setErr(e instanceof Error ? e.message : String(e));
        }
      } finally {
        setPending(null);
      }
    },
    [compId, r.room_id, expected, settings],
  );

  const revertClick = () => {
    if (!armed) {
      setArmed(true);
      armTimer.current = setTimeout(() => setArmed(false), 3000);
      return;
    }
    void doAction("revert");
  };

  // Whole stage is finished for the day: drop the controls, keep only an undo.
  if (!r.current && r.counts.pending === 0 && total > 0) {
    return (
      <div
        ref={cardRef}
        className="flex scroll-mt-20 flex-col gap-1.5 rounded-xl border border-neutral-200 border-l-4 border-l-emerald-500 bg-white p-4 dark:border-neutral-800 dark:bg-neutral-900"
      >
        <h2 className="flex items-baseline justify-between gap-2.5 text-[15px] font-semibold">
          <span className="text-neutral-500 dark:text-neutral-400">
            {r.room_name}
          </span>
          <span className="text-xs font-normal text-emerald-600 dark:text-emerald-500">
            ✓ complete
          </span>
        </h2>
        <DisplayLink compId={compId} roomId={r.room_id} />
        <div className="text-[12.5px] text-neutral-400">
          All {total} activities run.
        </div>
        {!compact && (
          <StageNotes
            compId={compId}
            current={null}
            previous={r.previous}
            readOnly={readOnly}
          />
        )}
        {!readOnly && r.can_revert && (
          <button
            onClick={revertClick}
            disabled={pending !== null}
            className={`mt-1 self-start rounded-md border px-2 py-1 text-[12px] font-semibold disabled:opacity-40 ${
              armed
                ? "border-red-400 bg-red-50 text-red-700 dark:bg-red-950/40 dark:text-red-400"
                : "border-neutral-300 text-neutral-500 dark:border-neutral-600 dark:text-neutral-400"
            }`}
          >
            {pending === "revert" ? "…" : armed ? "Confirm undo" : "Undo last"}
          </button>
        )}
        {err && <div className="text-xs text-red-600">{err}</div>}
      </div>
    );
  }

  // Idle between rounds: the day was auto-marked ended (Finish on the last
  // round of today), there's just a break (lunch, checkin, ...) before the
  // next one, or this room hasn't run anything yet at all. Distinct from
  // "complete" above, which means the room has nothing left at all.
  // Advancing (below) gives the next round its own real start-timestamp,
  // whenever it actually happens -- never inherited from whatever ran before.
  if (!r.current && r.next_up.length) {
    const next = r.next_up[0];
    // Not just resuming after a same-day break -- actually starting a day
    // (explicitly ended, or nothing's run here yet at all).
    const startingDay = r.day_ended || r.counts.done === 0;
    return (
      <div
        ref={cardRef}
        className="flex scroll-mt-20 flex-col gap-1.5 rounded-xl border border-neutral-200 border-l-4 border-l-blue-500 bg-white p-4 dark:border-neutral-800 dark:bg-neutral-900"
      >
        <h2 className="flex items-baseline justify-between gap-2.5 text-[15px] font-semibold">
          <span>{r.room_name}</span>
          <span className="text-xs font-normal text-blue-600 dark:text-blue-400">
            {r.day_ended
              ? r.ended_day_number
                ? `Day ${r.ended_day_number} ended`
                : "Day ended"
              : (r.next_other?.name ?? "Idle")}
          </span>
        </h2>
        <DisplayLink compId={compId} roomId={r.room_id} />
        <div className="text-[12.5px] text-neutral-500">
          Next up: <span className="font-semibold">{next.name}</span>{" "}
          {fmtDay(next.scheduled_start, tz)} {fmtHM(next.scheduled_start, tz)}
        </div>
        {r.day_ended && r.day_ended_at && (
          <div className="text-[12.5px] text-neutral-500">
            ended {fmtHM(r.day_ended_at, tz)}
            {editDayMark != null ? (
              <span className="ml-1.5 inline-flex items-center gap-2">
                <input
                  type="datetime-local"
                  value={editDayMark}
                  onChange={(e) => setEditDayMark(e.target.value)}
                  className="rounded border border-neutral-300 bg-white px-1 py-0.5 dark:border-neutral-600 dark:bg-neutral-800"
                />
                <button
                  onClick={() => void saveDayMark()}
                  className="font-semibold text-blue-600 dark:text-blue-400"
                >
                  save
                </button>
                <button
                  onClick={() => setEditDayMark(null)}
                  className="text-neutral-500"
                >
                  cancel
                </button>
              </span>
            ) : (
              !readOnly && (
                <button
                  onClick={() =>
                    setEditDayMark(toDatetimeLocal(r.day_ended_at!))
                  }
                  className="ml-1.5 text-blue-600 dark:text-blue-400"
                  title="correct the recorded end-of-day time"
                >
                  adjust
                </button>
              )
            )}
          </div>
        )}
        <ParallelWarning r={r} />
        {!compact && (
          <StageNotes
            compId={compId}
            current={null}
            previous={r.previous}
            readOnly={readOnly}
          />
        )}
        <button
          data-advance
          onClick={() => void doAction("advance")}
          disabled={readOnly || pending !== null}
          className={`mt-1 w-full rounded-lg bg-blue-600 px-3 font-semibold text-white disabled:opacity-40 ${btnSize}`}
        >
          {pending === "advance"
            ? "…"
            : startingDay
              ? "Start day ▶"
              : "Advance ▶"}
        </button>
        {!readOnly && r.can_revert && (
          <button
            onClick={revertClick}
            disabled={pending !== null}
            className={`self-start rounded-md border px-2 py-1 text-[12px] font-semibold disabled:opacity-40 ${
              armed
                ? "border-red-400 bg-red-50 text-red-700 dark:bg-red-950/40 dark:text-red-400"
                : "border-neutral-300 text-neutral-500 dark:border-neutral-600 dark:text-neutral-400"
            }`}
          >
            {pending === "revert"
              ? "…"
              : armed
                ? "Confirm undo"
                : r.day_ended
                  ? "Undo end of day"
                  : "Undo finish"}
          </button>
        )}
        {err && <div className="text-xs text-red-600">{err}</div>}
      </div>
    );
  }

  // NOW line
  let nowNode: React.ReactNode = (
    <span className="font-normal text-neutral-400">· not started ·</span>
  );
  if (r.current) {
    const a = r.current;
    const name = a.group_label ? a.round_name : a.name;
    const grp = a.group_label ? <Tag>{a.group_label}</Tag> : null;
    if (!a.actual_start) {
      nowNode = (
        <>
          <span className="text-[15px] font-semibold leading-tight">
            {name}
          </span>{" "}
          {grp} <span className="text-neutral-500">not marked started</span>
        </>
      );
    } else {
      const late = startedLateMin(a);
      let tag: React.ReactNode = null;
      if (Math.abs(late) <= 180) {
        if (late >= 1.5) tag = <Tag tone="warn">{human(late)} late</Tag>;
        else if (late <= -1.5) tag = <Tag tone="ok">{human(late)} early</Tag>;
      }
      const plannedMin =
        (new Date(a.scheduled_end).getTime() -
          new Date(a.scheduled_start).getTime()) /
        60000;
      const overMin = minsSince(a.actual_start) - plannedMin;
      const overtime =
        plannedMin > 0 && overMin > 10 ? (
          <Tag tone="warn">over by {human(overMin)}</Tag>
        ) : null;
      nowNode = (
        <>
          <span className="text-[15px] font-semibold leading-tight">
            {name}
          </span>{" "}
          {grp}
          {tag}
          {overtime}
          {editStart != null ? (
            <div className="mt-1 flex items-center gap-2 text-[12.5px]">
              <input
                type="datetime-local"
                value={editStart}
                onChange={(e) => setEditStart(e.target.value)}
                className="rounded border border-neutral-300 bg-white px-1 py-0.5 dark:border-neutral-600 dark:bg-neutral-800"
              />
              <button
                onClick={() => void saveStart()}
                className="font-semibold text-blue-600 dark:text-blue-400"
              >
                save
              </button>
              <button
                onClick={() => setEditStart(null)}
                className="text-neutral-500"
              >
                cancel
              </button>
            </div>
          ) : (
            <div className="text-[12.5px] text-neutral-500">
              started {fmtHM(a.actual_start, tz)} · running{" "}
              {human(minsSince(a.actual_start))}
              {!readOnly && (
                <button
                  onClick={() => setEditStart(toDatetimeLocal(a.actual_start!))}
                  className="ml-1.5 text-blue-600 dark:text-blue-400"
                  title="correct the start time"
                >
                  adjust
                </button>
              )}
            </div>
          )}
        </>
      );
    }
  }

  // NEXT line
  let nextNode: React.ReactNode = (
    <span className="font-normal text-neutral-400">· nothing left ·</span>
  );
  if (r.next_up.length) {
    const a = r.next_up[0];
    const m = minsFromNow(a.scheduled_start);
    const over = m < 0 && Math.abs(m) <= 720;
    nextNode = (
      <>
        <span className="font-semibold">{a.name}</span>{" "}
        {over ? (
          <Tag tone="warn">{human(m)} late</Tag>
        ) : (
          <span className="text-[12.5px] text-neutral-500">
            {fmtDay(a.scheduled_start, tz)} {fmtHM(a.scheduled_start, tz)}
            {Math.abs(m) <= 720 ? ` · in ${human(m)}` : ""}
          </span>
        )}
        {r.next_up[1] && (
          <div className="text-[12.5px] text-neutral-500">
            then {r.next_up[1].name}
          </div>
        )}
      </>
    );
  }

  const ss = r.sibling_status;
  let sync: React.ReactNode = <span>&nbsp;</span>;
  if (ss?.waiting_on?.length)
    sync = (
      <span className="text-amber-600 dark:text-amber-500">
        ⏳ waiting on {ss.waiting_on.join(", ")} to start this round
      </span>
    );
  // the group-level ParallelWarning below says it more precisely
  else if (ss?.started_without_us?.length && !r.parallel_started)
    sync = (
      <span className="text-amber-600 dark:text-amber-500">
        ⏳ {ss.started_without_us.join(", ")}{" "}
        {ss.started_without_us.length > 1 ? "have" : "has"} already started this
        round
      </span>
    );
  else if (ss?.next_started)
    sync = (
      <span className="text-amber-600 dark:text-amber-500">
        ⏳ {ss.next_started.rooms.join(", ")}{" "}
        {ss.next_started.rooms.length > 1 ? "have" : "has"} already started{" "}
        {ss.next_started.round_name}
      </span>
    );
  else if (
    ss &&
    !ss.solo &&
    ss.in_sync &&
    ss.basis === "current" &&
    !r.parallel_started // the warning below would contradict it
  )
    sync = (
      <span className="text-emerald-600 dark:text-emerald-500">
        ✓ in sync with the other stage{ss.siblings.length > 1 ? "s" : ""}
      </span>
    );

  return (
    <div
      ref={cardRef}
      className={`flex scroll-mt-20 flex-col gap-2.5 rounded-xl border border-neutral-300 border-l-4 bg-white p-4 transition-shadow focus-within:ring-2 focus-within:ring-blue-500/40 dark:border-neutral-700 dark:bg-neutral-900 ${railClass[urgency(r)]}`}
    >
      <h2 className="flex items-baseline justify-between gap-2.5 text-[15px] font-semibold">
        <span>{r.room_name}</span>
        <span className="whitespace-nowrap text-xs font-normal text-neutral-400">
          {r.counts.done} / {total} done
        </span>
      </h2>
      <DisplayLink compId={compId} roomId={r.room_id} />
      <div className="h-1 overflow-hidden rounded bg-neutral-200 dark:bg-neutral-800">
        <div
          className="h-full bg-blue-500 transition-[width] duration-500"
          style={{ width: `${pct}%` }}
        />
      </div>
      <Row k="Now">{nowNode}</Row>
      {!compact && r.concurrent_others.length > 0 && (
        <div className="text-[12.5px] italic text-neutral-500">
          also open:{" "}
          {r.concurrent_others
            .map((o) => `${o.name} until ${fmtHM(o.expected_end, tz)}`)
            .join(", ")}
        </div>
      )}
      {isFMC && r.current && (
        <Row k="Timer">
          {timer ? (
            <span
              className={`font-semibold tabular-nums ${timer.expired ? "text-red-600 dark:text-red-400" : ""}`}
            >
              {timer.expired ? "Time's up" : timer.text}
              {!readOnly && (
                <button
                  onClick={() => void doTimer("timer_clear")}
                  disabled={timerPending}
                  className="ml-2 text-xs font-normal text-blue-600 disabled:opacity-40 dark:text-blue-400"
                >
                  clear
                </button>
              )}
            </span>
          ) : (
            !readOnly && (
              <span className="flex flex-wrap gap-2">
                <button
                  onClick={() => void doTimer("timer_start")}
                  disabled={timerPending}
                  className="rounded-md border border-neutral-300 px-2 py-0.5 text-[12px] font-semibold text-blue-600 disabled:opacity-40 dark:border-neutral-600 dark:text-blue-400"
                >
                  Start FMC timer (1h)
                </button>
                {r.current.timer_resumable && (
                  <button
                    onClick={() => void doTimer("timer_resume")}
                    disabled={timerPending}
                    className="rounded-md border border-neutral-300 px-2 py-0.5 text-[12px] font-semibold text-blue-600 disabled:opacity-40 dark:border-neutral-600 dark:text-blue-400"
                    title="undo the clear: the timer continues as if it was never stopped"
                  >
                    Resume cleared timer
                  </button>
                )}
              </span>
            )
          )}
        </Row>
      )}
      <Row k="Next">{nextNode}</Row>
      {r.next_other && (
        <div className="text-[12.5px] italic text-neutral-500">
          before that: {r.next_other.name}, expected{" "}
          {fmtHM(r.next_other.expected_start, tz)}
        </div>
      )}
      {!compact && !r.parallel_started && (
        <div className="min-h-[1.25em] text-[12.5px]">{sync}</div>
      )}
      <ParallelWarning r={r} />
      {!compact && (
        <StageNotes
          compId={compId}
          current={r.current}
          previous={r.previous}
          readOnly={readOnly}
        />
      )}
      <div className="mt-1 flex gap-2">
        <button
          data-advance
          onClick={() =>
            void doAction(endOfDay || hasBreak ? "finish" : "advance")
          }
          disabled={
            readOnly || pending !== null || (!r.next_up.length && !endOfDay)
          }
          className={`flex-1 rounded-lg px-3 font-semibold text-white transition-opacity disabled:opacity-40 ${btnSize} ${
            endOfDay
              ? "bg-emerald-600"
              : hasBreak
                ? "bg-indigo-600"
                : "bg-blue-600"
          }`}
        >
          {pending === "advance" || pending === "finish"
            ? "…"
            : endOfDay
              ? "Finish stage ✓"
              : hasBreak
                ? "Finish ✓"
                : "Advance ▶"}
        </button>
        <button
          onClick={revertClick}
          disabled={readOnly || pending !== null || !r.can_revert}
          className={`rounded-lg border px-3 font-semibold disabled:opacity-40 ${btnSize} ${
            armed
              ? "border-red-400 bg-red-50 text-red-700 dark:bg-red-950/40 dark:text-red-400"
              : "border-neutral-300 text-neutral-600 dark:border-neutral-600 dark:text-neutral-300"
          }`}
        >
          {pending === "revert" ? "…" : armed ? "Confirm undo" : "Revert ↺"}
        </button>
      </div>
      {err && <div className="text-xs text-red-600">{err}</div>}
    </div>
  );
};

// A split round's parallel groups must start together: another stage already
// started the group this one is about to start. Info at first, a warning
// once it's been long enough that the starts count as non-simultaneous
// (3 min, same threshold as the post-comp check).
function ParallelWarning({ r }: { r: RoomView }) {
  const p = r.parallel_started;
  const next = r.next_up[0];
  if (!p || !next) return null;
  const ago = Math.max(0, minsSince(p.started_at));
  const late = ago >= 3;
  const what = next.group_label
    ? `${next.round_name} ${next.group_label}`
    : next.name;
  return (
    <div
      role={late ? "alert" : undefined}
      className={`text-[12.5px] ${
        late
          ? "-mx-2 rounded-md bg-red-50 px-2 py-1 font-semibold text-red-700 dark:bg-red-950/40 dark:text-red-400"
          : "text-amber-700 dark:text-amber-500"
      }`}
    >
      {late ? "⚠ " : "⏱ "}
      {p.rooms.join(", ")} started {what}{" "}
      {ago < 1 ? "just now" : `${human(ago)} ago`}
      {late
        ? ": parallel groups must start together, start it now"
        : ", start it together"}
    </div>
  );
}

function DisplayLink({ compId, roomId }: { compId: string; roomId: number }) {
  return (
    <a
      href={`/${compId}/display/${roomId}`}
      target="_blank"
      rel="noopener noreferrer"
      className="self-start text-[12px] font-normal text-nowrap text-blue-600 hover:underline dark:text-blue-400"
      title="open this stage's TV display in a new tab"
    >
      Display ↗
    </a>
  );
}

function Row({ k, children }: { k: string; children: React.ReactNode }) {
  return (
    <div className="grid grid-cols-[44px_1fr] items-baseline gap-2.5 text-[13.5px]">
      <div className="pt-px text-[10.5px] uppercase tracking-wider text-neutral-400">
        {k}
      </div>
      <div>{children}</div>
    </div>
  );
}

function Tag({
  children,
  tone,
}: {
  children: React.ReactNode;
  tone?: "warn" | "ok";
}) {
  const cls =
    tone === "warn"
      ? "text-amber-700 border-amber-300 bg-amber-50 dark:text-amber-400 dark:border-amber-800 dark:bg-amber-950/40"
      : tone === "ok"
        ? "text-emerald-700 border-transparent"
        : "border-neutral-300 dark:border-neutral-600";
  return (
    <span
      className={`ml-1.5 inline-block rounded-full border px-2 py-px text-[11px] font-semibold ${cls}`}
    >
      {children}
    </span>
  );
}

export function AdminConsole({ compId }: { compId: string }) {
  const { state, status } = useLiveState(compId);
  const tz = state?.timezone ?? "UTC";
  const [clock, setClock] = useState(() => nowClock(tz));
  const [session, setSession] = useState<CompetitionSession | null>(null);
  const [syncMsg, setSyncMsg] = useState<{
    text: string;
    kind: "ok" | "err";
  } | null>(null);
  const [syncing, setSyncing] = useState(false);
  const cards = useRef<(HTMLDivElement | null)[]>([]);
  const [settings, updateSettings] = useConsoleSettings(compId);
  const rooms = state?.rooms ?? [];
  const visibleRooms = settings.stages
    ? rooms.filter((r) => settings.stages!.includes(r.room_id))
    : rooms;
  const filtered = visibleRooms.length < rooms.length;
  // every stage has run everything: time to wrap up in the report
  const allDone =
    rooms.length > 0 &&
    rooms.every(
      (r) => !r.current && r.counts.pending === 0 && r.counts.done > 0,
    );

  // Sound: alert once per stage+group when another stage started its
  // parallel group 3+ min ago (the same moment the card turns red). The
  // console re-renders on its clock tick, so this re-checks as time passes.
  const alerted = useRef(new Set<string>());
  useEffect(() => {
    if (!settings.sound) return;
    for (const r of visibleRooms) {
      const p = r.parallel_started;
      if (!p || minsSince(p.started_at) < 3) continue;
      const key = `${r.room_id}:${p.started_at}`;
      if (!alerted.current.has(key)) {
        alerted.current.add(key);
        beep("alert");
      }
    }
  });

  const doReconcile = useCallback(async () => {
    if (
      !confirm(
        "Pull the latest schedule from WCA and merge it into the live board? Rounds already run are kept.",
      )
    )
      return;
    setSyncing(true);
    setSyncMsg(null);
    try {
      const r = await reconcile(compId);
      const bits = [
        r.added ? `+${r.added} added` : "",
        r.updated ? `${r.updated} updated` : "",
        r.removed ? `−${r.removed} removed` : "",
        r.orphaned ? `${r.orphaned} kept from history` : "",
        r.new_rooms ? `+${r.new_rooms} stage(s)` : "",
      ].filter(Boolean);
      setSyncMsg({
        text: `Schedule synced: ${bits.join(", ") || "no changes"}.`,
        kind: "ok",
      });
    } catch (e) {
      setSyncMsg({
        text: e instanceof Error ? e.message : String(e),
        kind: "err",
      });
    } finally {
      setSyncing(false);
    }
  }, [compId]);

  const doPushWCIF = useCallback(
    async (file: File) => {
      if (!confirm(`Upload ${file.name} to WCA as the schedule of ${compId}?`))
        return;
      setSyncing(true);
      setSyncMsg(null);
      try {
        await pushWCIF(compId, file);
        setSyncMsg({
          text: "WCIF uploaded to WCA. Use “Sync schedule” to pull it into the board.",
          kind: "ok",
        });
      } catch (e) {
        setSyncMsg({
          text: e instanceof Error ? e.message : String(e),
          kind: "err",
        });
      } finally {
        setSyncing(false);
      }
    },
    [compId],
  );

  useEffect(() => {
    const t = setInterval(
      () => setClock(nowClock(state?.timezone ?? "UTC")),
      15000,
    );
    return () => clearInterval(t);
  }, [state?.timezone]);

  useEffect(() => {
    getCompetitionSession(compId)
      .then(setSession)
      .catch(() => {});
  }, [compId]);

  // 1-9 focuses stage N's primary button (Enter/Space to activate).
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (
        e.target instanceof HTMLInputElement ||
        e.metaKey ||
        e.ctrlKey ||
        e.altKey
      )
        return;
      const n = Number(e.key);
      if (n >= 1 && n <= 9) {
        const el = cards.current[n - 1];
        el?.scrollIntoView({ block: "nearest", behavior: "smooth" });
        el?.querySelector<HTMLButtonElement>("button[data-advance]")?.focus();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const needsLogin = session?.wca_configured && !session.logged_in;
  const notDelegate = session?.logged_in && session.is_operator === false;
  const readOnly = Boolean(needsLogin || notDelegate);

  // Average start-time drift across stages with a round in progress.
  const drift = (() => {
    const late = (state?.rooms ?? [])
      .filter((r) => r.current?.actual_start)
      .map((r) => startedLateMin(r.current!))
      .filter((m) => Math.abs(m) <= 240);
    if (!late.length) return null;
    const avg = late.reduce((a, b) => a + b, 0) / late.length;
    if (Math.abs(avg) < 5)
      return { text: "on schedule", cls: "text-neutral-500" };
    return {
      text: `${human(avg)} ${avg > 0 ? "behind" : "ahead"}`,
      cls:
        avg > 0
          ? "text-amber-600 dark:text-amber-500"
          : "text-emerald-600 dark:text-emerald-500",
    };
  })();

  return (
    <div>
      <AppBar
        compId={compId}
        title={state?.competition_name}
        page="console"
        status={
          <span className="flex items-center gap-3">
            <span className="tabular-nums text-sm text-neutral-500">
              {clock}
            </span>
            {drift && (
              <span
                className={`text-xs ${drift.cls}`}
                title="average start-time drift across stages currently running a round"
              >
                {drift.text}
              </span>
            )}
            <span
              className={`inline-flex items-center gap-1.5 text-xs ${status === "live" ? "text-emerald-600" : "text-amber-600"}`}
            >
              <span
                className={`h-1.5 w-1.5 rounded-full ${status === "live" ? "bg-emerald-500" : "animate-pulse bg-amber-500"}`}
              />
              {status === "live"
                ? "live"
                : status === "connecting"
                  ? "connecting"
                  : "reconnecting"}
            </span>
          </span>
        }
        actions={
          <>
            {!readOnly && state?.rooms.length ? (
              <button
                onClick={() => void doReconcile()}
                disabled={syncing}
                className="text-blue-600 disabled:opacity-50 dark:text-blue-400"
                title="pull the delegate's latest schedule edits from WCA"
              >
                {syncing ? "Syncing…" : "Sync schedule"}
              </button>
            ) : null}
            {!readOnly && session?.logged_in ? (
              <label
                className="cursor-pointer text-blue-600 dark:text-blue-400"
                title="upload a WCIF file to WCA (replaces the competition's WCIF there)"
              >
                Upload WCIF
                <input
                  type="file"
                  accept=".json,application/json"
                  className="hidden"
                  disabled={syncing}
                  onChange={(e) => {
                    const f = e.target.files?.[0];
                    e.target.value = "";
                    if (f) void doPushWCIF(f);
                  }}
                />
              </label>
            ) : null}
            <a
              href={`/api/competitions/${compId}/wcif.json`}
              className="text-blue-600 dark:text-blue-400"
              title="the raw WCIF this competition was last loaded from, for debugging"
            >
              Download WCIF
            </a>
            <span className="flex-1" />
            {filtered && (
              <span className="text-neutral-500">
                {visibleRooms.length} of {rooms.length} stages
              </span>
            )}
            <ConsoleSettingsMenu
              settings={settings}
              update={updateSettings}
              rooms={rooms}
            />
          </>
        }
      />

      {syncMsg && (
        <div
          className={`px-5 py-2 text-[13px] ${syncMsg.kind === "ok" ? "bg-emerald-100 text-emerald-900 dark:bg-emerald-950/50 dark:text-emerald-200" : "bg-red-100 text-red-900 dark:bg-red-950/50 dark:text-red-200"}`}
        >
          {syncMsg.text}
        </div>
      )}

      {needsLogin && (
        <div className="flex items-center justify-between gap-3 bg-amber-100 px-5 py-2 text-[13px] text-amber-900 dark:bg-amber-950/50 dark:text-amber-200">
          <span>
            Sign in with your WCA account to advance rounds or change the
            competition.
          </span>
          <Link
            href="/login"
            className="shrink-0 rounded-md bg-amber-600 px-3 py-1 font-semibold text-white"
          >
            Log in with WCA
          </Link>
        </div>
      )}

      {notDelegate && (
        <div className="bg-red-100 px-5 py-2 text-[13px] text-red-900 dark:bg-red-950/50 dark:text-red-200">
          Signed in as <b>{session?.user?.name}</b>, not listed as a delegate of{" "}
          {state?.competition_id ?? "this competition"}. The controls are
          read-only.{" "}
          <Link href="/logout" className="underline">
            Sign out
          </Link>
        </div>
      )}

      {allDone && (
        <div className="flex flex-wrap items-center justify-between gap-3 bg-emerald-100 px-5 py-2.5 text-[13px] text-emerald-900 dark:bg-emerald-950/50 dark:text-emerald-200">
          <span>
            ✓ Every stage has finished. Time to wrap up: check the recorded
            times and make the report.
          </span>
          <Link
            href={`/${compId}/report`}
            className="shrink-0 rounded-md bg-emerald-700 px-3 py-1 font-semibold text-white"
          >
            Wrap up in the report →
          </Link>
        </div>
      )}

      {visibleRooms.length > 1 && !settings.compact && (
        <p className="hidden px-5 pt-3 text-[11.5px] text-neutral-400 sm:block">
          Tip: press{" "}
          <kbd className="rounded border border-neutral-300 px-1 dark:border-neutral-600">
            1
          </kbd>
          -
          <kbd className="rounded border border-neutral-300 px-1 dark:border-neutral-600">
            9
          </kbd>{" "}
          to jump to a stage, then Enter to advance.
        </p>
      )}

      <main className="grid grid-cols-1 gap-4 p-5 sm:grid-cols-[repeat(auto-fill,minmax(320px,1fr))]">
        {!state && (
          <div className="p-4 text-sm text-neutral-500">
            {status === "reconnecting"
              ? "Can't reach the server, retrying…"
              : "Loading…"}
          </div>
        )}
        {state && state.rooms.length === 0 && (
          <div className="rounded-xl border border-neutral-300 bg-white p-4 text-sm text-neutral-500 dark:border-neutral-700 dark:bg-neutral-900">
            No competition loaded.{" "}
            <Link href="/" className="text-blue-600 dark:text-blue-400">
              Choose one →
            </Link>
          </div>
        )}
        {visibleRooms.map((r, i) => (
          <Card
            key={r.room_id}
            compId={compId}
            r={r}
            tz={tz}
            readOnly={readOnly}
            settings={settings}
            cardRef={(el) => (cards.current[i] = el)}
          />
        ))}
      </main>
    </div>
  );
}
