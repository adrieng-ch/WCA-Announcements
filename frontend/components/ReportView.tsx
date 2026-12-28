"use client";

import Link from "next/link";
import { Fragment, useCallback, useEffect, useState } from "react";
import { AppBar } from "@/components/AppBar";
import { CleanupPanel } from "@/components/CleanupPanel";
import { Timeline } from "@/components/Timeline";
import { NON_SIMULTANEOUS_ID, WrapUp } from "@/components/WrapUp";
import {
  adjustTimes,
  getCompetitionSession,
  getReport,
  setNote,
} from "@/lib/api";
import { deltaLabel, fromDatetimeLocal, toDatetimeLocal } from "@/lib/format";
import { linesOf, minsBetween, pick, round1 } from "@/lib/reportLines";
import type {
  CompetitionSession,
  NonSimultaneousStart,
  Report,
  ReportActivity,
} from "@/lib/types";

const deltaCls = {
  late: "text-red-600 dark:text-red-400 font-semibold",
  early: "text-emerald-600 dark:text-emerald-400",
  flat: "text-neutral-500",
};

function Delta({ v }: { v: number | null }) {
  const d = deltaLabel(v);
  return <span className={`tabular-nums ${deltaCls[d.cls]}`}>{d.text}</span>;
}

function num(v: number | null, unit = "") {
  return v === null || v === undefined ? (
    <span className="text-neutral-500">·</span>
  ) : (
    `${v}${unit}`
  );
}

/** "Day 2 · 09:15": day omitted when it matches the planned day */
function dayTime(day: number, hm: string | null, refDay = 0): string {
  if (!hm) return "";
  return day && day !== refDay ? `Day ${day} · ${hm}` : hm;
}

export function ReportView({ compId }: { compId: string }) {
  const [rep, setRep] = useState<Report | null>(null);
  const [err, setErr] = useState("");
  const [session, setSession] = useState<CompetitionSession | null>(null);
  // bumped on every reload so the cleanup panel re-checks after a manual adjust
  const [rev, setRev] = useState(0);
  const [view, setView] = useState<View>("rounds");
  const [layout, setLayout] = useState<"table" | "timeline">("table");

  const load = useCallback(
    () =>
      getReport(compId).then(
        (rep) => {
          setRep(rep);
          setRev((r) => r + 1);
        },
        (e) => setErr(String(e)),
      ),
    [compId],
  );

  useEffect(() => {
    void load();
    getCompetitionSession(compId)
      .then(setSession)
      .catch(() => {});
  }, [load, compId]);

  const canEdit = session?.is_operator !== false;

  if (err)
    return (
      <div className="p-8 text-sm text-red-600">
        Could not load report: {err}
      </div>
    );
  if (!rep) return <div className="p-8 text-sm text-neutral-500">Loading…</div>;

  const rooms = rep.rooms ?? [];
  const activities = rep.activities ?? [];
  const operatorLog = rep.operator_log ?? [];
  const o = rep.overall;
  const byRoom = new Map<string, ReportActivity[]>();
  for (const a of activities) {
    if (!byRoom.has(a.room)) byRoom.set(a.room, []);
    byRoom.get(a.room)!.push(a);
  }

  if (rooms.length === 0) {
    return (
      <div className="p-8 text-sm text-neutral-500">
        No competition loaded yet: nothing to report.{" "}
        <Link href="/" className="text-blue-600 dark:text-blue-400">
          Choose one →
        </Link>
      </div>
    );
  }

  return (
    <div>
      <AppBar
        compId={compId}
        title={rep.competition_name}
        page="report"
        actions={
          <>
            <span
              role="group"
              aria-label="layout"
              className="inline-flex overflow-hidden rounded-lg border border-neutral-300 text-sm dark:border-neutral-700"
            >
              {(["table", "timeline"] as const).map((v) => (
                <button
                  key={v}
                  onClick={() => setLayout(v)}
                  aria-pressed={layout === v}
                  className={`px-2.5 py-1.5 ${layout === v ? "bg-blue-600 text-white" : "text-blue-600 dark:text-blue-400"}`}
                  title={
                    v === "table"
                      ? "planned vs actual, line by line, one stage per section"
                      : "every stage side by side on a time axis, one day at a time"
                  }
                >
                  {v === "table" ? "Table" : "Timeline"}
                </button>
              ))}
            </span>
            <span
              role="group"
              aria-label="detail level"
              className="inline-flex overflow-hidden rounded-lg border border-neutral-300 text-sm dark:border-neutral-700"
            >
              {(["rounds", "groups"] as const).map((v) => (
                <button
                  key={v}
                  onClick={() => setView(v)}
                  aria-pressed={view === v}
                  className={`px-2.5 py-1.5 ${view === v ? "bg-blue-600 text-white" : "text-blue-600 dark:text-blue-400"}`}
                  title={
                    v === "rounds"
                      ? "one line per round on each stage; expand one to see its groups"
                      : "every group on its own line"
                  }
                >
                  {v === "rounds" ? "Rounds" : "Groups"}
                </button>
              ))}
            </span>
            <button
              onClick={() => window.print()}
              className="rounded-lg border border-neutral-300 px-2.5 py-1.5 text-sm text-blue-600 dark:border-neutral-700 dark:text-blue-400"
            >
              Print / PDF
            </button>
            <details className="relative">
              <summary className="cursor-pointer list-none rounded-lg border border-neutral-300 px-2.5 py-1.5 text-sm text-blue-600 dark:border-neutral-700 dark:text-blue-400">
                Download ▾
              </summary>
              <div className="absolute right-0 z-20 mt-1 flex w-56 flex-col rounded-lg border border-neutral-300 bg-white py-1 text-sm shadow-lg dark:border-neutral-700 dark:bg-neutral-900">
                {[
                  [
                    "report.csv",
                    "Report (CSV)",
                    "every activity, planned vs actual",
                  ],
                  [
                    "log.csv",
                    "Operator log (CSV)",
                    "every click, adjust and resolve",
                  ],
                  [
                    "wcif.json",
                    "WCIF (JSON)",
                    "the raw schedule this was loaded from, for debugging",
                  ],
                ].map(([file, label, hint]) => (
                  <a
                    key={file}
                    href={`/api/competitions/${compId}/${file}`}
                    title={hint}
                    className="px-3 py-1.5 text-blue-600 hover:bg-neutral-100 dark:text-blue-400 dark:hover:bg-neutral-800"
                  >
                    {label}
                  </a>
                ))}
              </div>
            </details>
            <span className="flex-1" />
            <span className="text-[12.5px] text-neutral-500">
              generated {rep.generated_at.replace("T", " ").replace(/\..*/, "")}{" "}
              UTC · times in {rep.timezone || "venue tz"}
            </span>
          </>
        }
      />
      {/* the bar doesn't print: the PDF gets its own title */}
      <div className="hidden px-5 pb-2 print:block">
        <h1 className="text-[15px] font-semibold">
          {rep.competition_name || rep.competition_id} · planned vs actual
        </h1>
        <div className="text-[11px]">
          generated {rep.generated_at.replace("T", " ").replace(/\..*/, "")} UTC
          · times in {rep.timezone || "venue tz"}
        </div>
      </div>

      <main className="mx-auto max-w-6xl p-5">
        {!rep.complete && (
          <div className="mb-4 rounded-lg border border-amber-300 bg-amber-50 px-3.5 py-2.5 text-[13px] text-amber-700 print:hidden dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-400">
            ⚠ Provisional report:{" "}
            {[
              o.not_run ? `${o.not_run} not run yet` : "",
              o.still_running
                ? `${o.still_running} still marked in progress (use "Finish" on the console)`
                : "",
            ]
              .filter(Boolean)
              .join(", ") || "competition not finished"}
            . Re-open this page once the competition is over.
          </div>
        )}

        {layout === "timeline" && (
          <Timeline
            rooms={rooms.map((r) => r.room)}
            activities={activities}
            slots={rep.non_simultaneous_starts ?? []}
            tz={rep.timezone}
            live={!rep.complete}
            view={view}
            detail={(acts) => (
              <ActivityTable
                compId={compId}
                activities={acts}
                canEdit={canEdit}
                onSaved={load}
                view="groups"
              />
            )}
          />
        )}

        {rep.complete && canEdit ? (
          <WrapUp
            compId={compId}
            rev={rev}
            slots={rep.non_simultaneous_starts ?? []}
            onApplied={load}
          />
        ) : (
          <div className="mb-5 rounded-xl border border-neutral-300 bg-white p-4 print:hidden dark:border-neutral-700 dark:bg-neutral-900">
            <div className="mb-1.5 flex items-baseline justify-between text-[13px]">
              <span className="font-semibold">Overall progress</span>
              <span className="text-neutral-500">
                {o.ran} / {o.activities} activities run
                {o.not_run
                  ? ` · ${o.not_run} ${rep.complete ? "skipped" : "not run yet"}`
                  : ""}
              </span>
            </div>
            <div className="h-2 overflow-hidden rounded bg-neutral-200 dark:bg-neutral-800">
              <div
                className="h-full bg-blue-500"
                style={{
                  width: `${o.activities ? (o.ran / o.activities) * 100 : 0}%`,
                }}
              />
            </div>
          </div>
        )}

        {canEdit && <CleanupPanel compId={compId} rev={rev} onApplied={load} />}

        {layout === "table" &&
          rooms.map((rm) => {
            const sd = rm.start_delta;
            const meta = [
              `ran ${rm.ran}/${rm.activities}`,
              sd ? `mean start ${deltaLabel(sd.mean_min).text}` : "",
              sd ? `worst ${deltaLabel(sd.max_min).text}` : "",
              // the whole-stage comparison only means something once it's done
              rm.ran === rm.activities &&
              rm.actual_window_min != null &&
              rm.planned_window_min != null
                ? `ran ${deltaLabel(rm.actual_window_min - rm.planned_window_min).text} vs plan`
                : "",
            ]
              .filter(Boolean)
              .join(" · ");
            return (
              <section
                key={rm.room}
                className="print-sheet mb-4 overflow-hidden rounded-xl border border-neutral-300 bg-white dark:border-neutral-700 dark:bg-neutral-900"
              >
                <h2 className="flex items-baseline justify-between gap-3 border-b border-neutral-200 px-4 py-3 text-sm font-semibold dark:border-neutral-800">
                  <span>{rm.room}</span>
                  <span className="text-[12.5px] font-normal text-neutral-500">
                    {meta}
                  </span>
                </h2>
                <ActivityTable
                  compId={compId}
                  activities={byRoom.get(rm.room) ?? []}
                  canEdit={canEdit}
                  onSaved={load}
                  view={view}
                />
              </section>
            );
          })}

        <NonSimultaneousStarts
          slots={rep.non_simultaneous_starts ?? []}
          compId={compId}
          canEdit={canEdit}
          onSaved={load}
        />

        <details className="mt-2 print:hidden">
          <summary className="cursor-pointer text-sm text-blue-600 dark:text-blue-400">
            Operator log ({operatorLog.length} advance/finish/revert actions)
          </summary>
          <section className="mt-2 overflow-x-auto rounded-xl border border-neutral-300 bg-white dark:border-neutral-700 dark:bg-neutral-900 print:overflow-visible">
            <table className="w-full min-w-140 border-collapse text-[13px] print:min-w-0">
              <thead>
                <tr className="border-b border-neutral-200 text-[11px] uppercase tracking-wide text-neutral-400 dark:border-neutral-800">
                  <Th>Time</Th>
                  <Th>Room</Th>
                  <Th>Action</Th>
                  <Th>Activity</Th>
                </tr>
              </thead>
              <tbody className="divide-y divide-neutral-200 dark:divide-neutral-800">
                {operatorLog.map((e, i) => (
                  <tr key={i}>
                    <Td>
                      {e.occurred_at_day
                        ? `Day ${e.occurred_at_day} · ${e.occurred_at_hm}`
                        : e.occurred_at_local}
                    </Td>
                    <Td>{e.room}</Td>
                    <Td>{e.action}</Td>
                    <Td>{e.name}</Td>
                  </tr>
                ))}
              </tbody>
            </table>
          </section>
        </details>
      </main>
    </div>
  );
}

/** planned vs actual, one line per activity (or folded round), with
 * adjust and note editors: a stage's section, or a timeline block's lines */
function ActivityTable({
  compId,
  activities,
  canEdit,
  onSaved,
  view,
}: {
  compId: string;
  activities: ReportActivity[];
  canEdit: boolean;
  onSaved: () => Promise<void> | void;
  view: View;
}) {
  return (
    <div className="overflow-x-auto print:overflow-visible">
      <table className="w-full min-w-140 border-collapse text-[13px] print:min-w-0">
        <thead>
          <tr className="border-b border-neutral-200 text-[11px] uppercase tracking-wide text-neutral-400 dark:border-neutral-800">
            <Th>Activity</Th>
            <Th>Planned start</Th>
            <Th>Actual start</Th>
            <Th right>Δ start</Th>
            <Th right cls="print:hidden">
              Plan dur
            </Th>
            <Th right cls="print:hidden">
              Actual dur
            </Th>
            <Th right>Δ dur</Th>
            <Th>Planned end</Th>
            <Th>Actual end</Th>
            <Th right>Δ end</Th>
          </tr>
        </thead>
        <ActivityRows
          compId={compId}
          activities={activities}
          canEdit={canEdit}
          onSaved={onSaved}
          view={view}
        />
      </table>
    </div>
  );
}

function ActivityRows({
  compId,
  activities,
  canEdit,
  onSaved,
  view,
}: {
  compId: string;
  activities: ReportActivity[];
  canEdit: boolean;
  onSaved: () => Promise<void> | void;
  view: View;
}) {
  // rounds unfolded in the "rounds" view, by linesOf key
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  const [editing, setEditing] = useState<number | null>(null);
  const [start, setStart] = useState("");
  const [end, setEnd] = useState("");
  const [busy, setBusy] = useState(false);
  const [rowErr, setRowErr] = useState("");
  const [noting, setNoting] = useState<number | null>(null);
  const [noteText, setNoteText] = useState("");

  const openNote = (a: ReportActivity) => {
    setNoting(a.activity_id);
    setNoteText(a.note);
    setRowErr("");
  };

  const saveNote = async (a: ReportActivity, text: string) => {
    setBusy(true);
    setRowErr("");
    try {
      await setNote(compId, a.activity_id, text);
      setNoting(null);
      await onSaved();
    } catch (e) {
      setRowErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const open = (a: ReportActivity) => {
    setEditing(a.activity_id);
    setStart(a.actual_start_utc ? toDatetimeLocal(a.actual_start_utc) : "");
    setEnd(a.actual_end_utc ? toDatetimeLocal(a.actual_end_utc) : "");
    setRowErr("");
  };

  const save = async (a: ReportActivity) => {
    setBusy(true);
    setRowErr("");
    try {
      await adjustTimes(
        compId,
        a.activity_id,
        start ? fromDatetimeLocal(start) : null,
        hasEnd(a) && end ? fromDatetimeLocal(end) : null,
      );
      setEditing(null);
      await onSaved();
    } catch (e) {
      setRowErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  // opens the one editor for both times; shown next to start and end
  const adjustButton = (a: ReportActivity) =>
    canEdit &&
    !a.derived &&
    (a.ran || !a.is_round) &&
    editing !== a.activity_id && (
      <button
        onClick={() => open(a)}
        className="ml-1.5 text-blue-600 print:hidden dark:text-blue-400"
        title="correct the recorded times"
      >
        {a.ran ? "adjust" : "set"}
      </button>
    );

  const inputCls =
    "rounded border border-neutral-300 bg-white px-1 py-0.5 dark:border-neutral-600 dark:bg-neutral-800";

  const renderActivity = (a: ReportActivity) => (
    <Fragment key={a.activity_id}>
      {/* a shown note reads as part of its line: no divider between them */}
      <tr
        className={`${a.ran ? "" : "text-neutral-400"} ${a.note && noting !== a.activity_id ? "border-b-0" : ""}`}
      >
        <Td>
          {a.group_number != null ? a.round_name : a.name}
          {a.group_number != null && (
            <span className="ml-1 text-neutral-500">G{a.group_number}</span>
          )}
          {!a.ran && a.is_round && " (not run)"}
          {a.derived && (
            <span
              className="ml-1 text-neutral-500"
              title="scheduled on another stage; timed from this stage's own rounds around it"
            >
              (venue-wide)
            </span>
          )}
          {canEdit && !a.derived && noting !== a.activity_id && (
            <button
              onClick={() => openNote(a)}
              className="ml-1.5 text-blue-600 print:hidden dark:text-blue-400"
              title="explain this line, e.g. why it ran late"
            >
              {a.note ? "edit note" : "+ note"}
            </button>
          )}
        </Td>
        <Td>{`Day ${a.day_number} · ${a.scheduled_start_hm}`}</Td>
        <Td>
          {a.actual_start_hm ? (
            dayTime(a.actual_start_day, a.actual_start_hm, a.day_number)
          ) : (
            <span className="text-neutral-500">·</span>
          )}
          {adjustButton(a)}
        </Td>
        <Td right>
          <Delta v={a.start_delta_min} />
        </Td>
        <Td right cls="print:hidden">
          {num(a.planned_duration_min, "m")}
        </Td>
        <Td right cls="print:hidden">
          {num(a.actual_duration_min, "m")}
        </Td>
        <Td right>
          <Delta v={a.duration_delta_min} />
        </Td>
        <Td>{`Day ${a.day_number} · ${a.scheduled_end_hm}`}</Td>
        <Td>
          {a.actual_end_hm ? (
            dayTime(a.actual_end_day, a.actual_end_hm, a.day_number)
          ) : (
            <span className="text-neutral-500">·</span>
          )}
          {hasEnd(a) && adjustButton(a)}
        </Td>
        <Td right>
          <Delta v={a.end_delta_min} />
        </Td>
      </tr>
      {a.note && noting !== a.activity_id && (
        <tr>
          <td
            colSpan={10}
            className="px-3 pb-2 pt-0 text-[12.5px] italic text-neutral-600 dark:text-neutral-400"
          >
            ↳ {a.note}
            {a.note_by && (
              <span className="ml-1.5 not-italic text-neutral-400">
                · {a.note_by}
              </span>
            )}
          </td>
        </tr>
      )}
      {noting === a.activity_id && (
        <tr className="print:hidden">
          <td
            colSpan={10}
            className="bg-neutral-50 px-3 py-2 dark:bg-neutral-800/50"
          >
            <form
              onSubmit={(e) => {
                e.preventDefault();
                void saveNote(a, noteText);
              }}
              className="flex flex-wrap items-center gap-2 text-[12.5px]"
            >
              <input
                autoFocus
                value={noteText}
                onChange={(e) => setNoteText(e.target.value)}
                maxLength={500}
                placeholder="e.g. scrambler shortage, ran 15 min late"
                className={`${inputCls} min-w-0 flex-1 basis-64`}
              />
              <button
                type="submit"
                disabled={busy}
                className="font-semibold text-blue-600 disabled:opacity-50 dark:text-blue-400"
              >
                {busy ? "saving…" : "save"}
              </button>
              {a.note && (
                <button
                  type="button"
                  onClick={() => void saveNote(a, "")}
                  disabled={busy}
                  className="text-red-600 disabled:opacity-50"
                >
                  remove
                </button>
              )}
              <button
                type="button"
                onClick={() => setNoting(null)}
                className="text-neutral-500"
              >
                cancel
              </button>
              {rowErr && <span className="text-red-600">{rowErr}</span>}
            </form>
          </td>
        </tr>
      )}
      {editing === a.activity_id && (
        <tr className="print:hidden">
          <td
            colSpan={10}
            className="bg-neutral-50 px-3 py-2 dark:bg-neutral-800/50"
          >
            <div className="flex flex-wrap items-center gap-2 text-[12.5px]">
              <label className="flex items-center gap-1">
                start
                <input
                  type="datetime-local"
                  value={start}
                  onChange={(e) => setStart(e.target.value)}
                  className={inputCls}
                />
              </label>
              {hasEnd(a) && (
                <label className="flex items-center gap-1">
                  end
                  <input
                    type="datetime-local"
                    value={end}
                    onChange={(e) => setEnd(e.target.value)}
                    className={inputCls}
                  />
                </label>
              )}
              <button
                onClick={() => void save(a)}
                disabled={busy}
                className="font-semibold text-blue-600 disabled:opacity-50 dark:text-blue-400"
              >
                {busy ? "saving…" : "save"}
              </button>
              <button
                onClick={() => setEditing(null)}
                className="text-neutral-500"
              >
                cancel
              </button>
              <span className="text-neutral-400">
                (your device&apos;s time zone)
              </span>
              {rowErr && <span className="text-red-600">{rowErr}</span>}
            </div>
          </td>
        </tr>
      )}
    </Fragment>
  );

  return (
    <tbody className="divide-y divide-neutral-200 dark:divide-neutral-800">
      {view === "groups"
        ? activities.map(renderActivity)
        : linesOf(activities).map((l) =>
            "groups" in l ? (
              <Fragment key={l.key}>
                <RoundRow
                  groups={l.groups}
                  open={expanded.has(l.key)}
                  onToggle={() =>
                    setExpanded((m) => {
                      const n = new Set(m);
                      if (n.has(l.key)) n.delete(l.key);
                      else n.add(l.key);
                      return n;
                    })
                  }
                />
                {expanded.has(l.key) && l.groups.map(renderActivity)}
              </Fragment>
            ) : (
              renderActivity(l.a)
            ),
          )}
    </tbody>
  );
}

/** Split rounds whose parallel groups started >3 min apart (regulations
 * want them together), with each stage's start and note: for the delegate
 * report, so it prints. Correcting a late click with "adjust" drops a slot. */
function NonSimultaneousStarts({
  slots,
  compId,
  canEdit,
  onSaved,
}: {
  slots: NonSimultaneousStart[];
  compId: string;
  canEdit: boolean;
  onSaved: () => Promise<void> | void;
}) {
  if (slots.length === 0) return null;
  return (
    <section
      id={NON_SIMULTANEOUS_ID}
      className="print-sheet mb-4 scroll-mt-28 overflow-hidden rounded-xl border border-neutral-300 bg-white dark:border-neutral-700 dark:bg-neutral-900"
    >
      <h2 className="flex items-baseline justify-between gap-3 border-b border-neutral-200 px-4 py-3 text-sm font-semibold dark:border-neutral-800">
        <span>Non-simultaneous starts</span>
        <span className="text-[12.5px] font-normal text-neutral-500">
          split rounds whose parallel groups started more than 3 min apart
        </span>
      </h2>
      <div className="overflow-x-auto print:overflow-visible">
        <table className="w-full min-w-140 border-collapse text-[13px] print:min-w-0">
          <thead>
            <tr className="border-b border-neutral-200 text-[11px] uppercase tracking-wide text-neutral-400 dark:border-neutral-800">
              <Th>Planned</Th>
              <Th>Round</Th>
              <Th right>Apart</Th>
              <Th>Stage starts</Th>
            </tr>
          </thead>
          <tbody className="divide-y divide-neutral-200 dark:divide-neutral-800">
            {slots.map((sl) => (
              <tr
                key={`${sl.round_code}-${sl.day_number}-${sl.scheduled_start_hm}`}
                className="align-top"
              >
                <Td>{`Day ${sl.day_number} · ${sl.scheduled_start_hm}`}</Td>
                <Td>{sl.round_name}</Td>
                <Td right>
                  <span className="font-semibold text-red-600 dark:text-red-400">
                    {sl.spread_min}m
                  </span>
                </Td>
                <td className="px-3 py-1.5 print:px-1.5 print:py-0.5">
                  {sl.stages.map((st) => (
                    <div key={st.activity_id}>
                      <span className="whitespace-nowrap">
                        {st.room} {st.actual_start_hm}
                        {st.after_first_min > 0 && (
                          <span className="text-neutral-500">
                            {" "}
                            (+{st.after_first_min}m)
                          </span>
                        )}
                      </span>
                      <InlineNote
                        compId={compId}
                        activityId={st.activity_id}
                        note={st.note}
                        canEdit={canEdit}
                        onSaved={onSaved}
                      />
                    </div>
                  ))}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}

/** a note shown after a line, editable in place (the delegate-report notes
 * on non-simultaneous starts) */
function InlineNote({
  compId,
  activityId,
  note,
  canEdit,
  onSaved,
}: {
  compId: string;
  activityId: number;
  note: string;
  canEdit: boolean;
  onSaved: () => Promise<void> | void;
}) {
  const [text, setText] = useState<string | null>(null); // null = not editing
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const save = async () => {
    setBusy(true);
    setErr("");
    try {
      await setNote(compId, activityId, text ?? "");
      setText(null);
      await onSaved();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };
  if (text !== null)
    return (
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
        className="mt-1 flex flex-wrap items-center gap-2 print:hidden"
      >
        <input
          autoFocus
          value={text}
          onChange={(e) => setText(e.target.value)}
          maxLength={500}
          placeholder="why, e.g. scramblers were late on this stage"
          className="min-w-0 flex-1 basis-56 rounded border border-neutral-300 bg-white px-1.5 py-0.5 dark:border-neutral-600 dark:bg-neutral-800"
        />
        <button
          type="submit"
          disabled={busy}
          className="font-semibold text-blue-600 disabled:opacity-50 dark:text-blue-400"
        >
          {busy ? "saving…" : "save"}
        </button>
        <button
          type="button"
          onClick={() => setText(null)}
          className="text-neutral-500"
        >
          cancel
        </button>
        {err && <span className="text-red-600">{err}</span>}
      </form>
    );
  return (
    <>
      {note && (
        <span className="ml-1.5 italic text-neutral-600 dark:text-neutral-400">
          ↳ {note}
        </span>
      )}
      {canEdit && (
        <button
          onClick={() => setText(note)}
          className="ml-1.5 text-blue-600 print:hidden dark:text-blue-400"
        >
          {note ? "edit" : "+ note"}
        </button>
      )}
    </>
  );
}

type View = "rounds" | "groups";

/** One stage's whole round: first group's start to last group's end, so a
 * delay piled onto one group (or late group-to-group clicks) washes out. */
function RoundRow({
  groups,
  open,
  onToggle,
}: {
  groups: ReportActivity[];
  open: boolean;
  onToggle: () => void;
}) {
  const ps = pick(groups, (g) => g.scheduled_start_utc, false)!;
  const pe = pick(groups, (g) => g.scheduled_end_utc, true)!;
  const as = pick(groups, (g) => g.actual_start_utc, false);
  const finished = groups.every((g) => g.actual_end_utc && !g.still_running);
  const ae = finished ? pick(groups, (g) => g.actual_end_utc, true) : null;
  const ran = groups.filter((g) => g.ran).length;
  const notes = groups.filter((g) => g.note).length;

  const plannedDur = minsBetween(ps.scheduled_start_utc, pe.scheduled_end_utc);
  const actualDur =
    as && ae ? minsBetween(as.actual_start_utc!, ae.actual_end_utc!) : null;
  return (
    <tr className={ran ? "" : "text-neutral-400"}>
      <Td>
        <button
          onClick={onToggle}
          aria-expanded={open}
          className="mr-1 w-3 text-neutral-500 print:hidden"
          title={open ? "hide groups" : "show groups"}
        >
          {open ? "▾" : "▸"}
        </button>
        {ps.round_name}
        <span className="ml-1 text-neutral-500">
          {groups.length} groups
          {ran < groups.length && ` (${ran} run)`}
        </span>
        {notes > 0 && (
          <span
            className="ml-1 text-neutral-500"
            title="groups with a note: expand to read them"
          >
            📝{notes > 1 ? notes : ""}
          </span>
        )}
      </Td>
      <Td>{`Day ${ps.day_number} · ${ps.scheduled_start_hm}`}</Td>
      <Td>
        {as ? (
          dayTime(as.actual_start_day, as.actual_start_hm, ps.day_number)
        ) : (
          <span className="text-neutral-500">·</span>
        )}
      </Td>
      <Td right>
        <Delta
          v={
            as
              ? minsBetween(ps.scheduled_start_utc, as.actual_start_utc!)
              : null
          }
        />
      </Td>
      <Td right cls="print:hidden">
        {num(plannedDur, "m")}
      </Td>
      <Td right cls="print:hidden">
        {num(actualDur, "m")}
      </Td>
      <Td right>
        <Delta v={actualDur != null ? round1(actualDur - plannedDur) : null} />
      </Td>
      <Td>{`Day ${pe.day_number} · ${pe.scheduled_end_hm}`}</Td>
      <Td>
        {ae ? (
          dayTime(ae.actual_end_day, ae.actual_end_hm, pe.day_number)
        ) : (
          <span className="text-neutral-500">·</span>
        )}
      </Td>
      <Td right>
        <Delta
          v={ae ? minsBetween(pe.scheduled_end_utc, ae.actual_end_utc!) : null}
        />
      </Td>
    </tr>
  );
}

/** a finished round, or a logistics block (only ever set with both times) */
function hasEnd(a: ReportActivity): boolean {
  return a.status === "done" || !a.is_round;
}

function Th({
  children,
  right,
  cls = "",
}: {
  children: React.ReactNode;
  right?: boolean;
  cls?: string;
}) {
  return (
    <th
      className={`whitespace-nowrap px-3 py-1.5 font-semibold print:px-1.5 ${right ? "text-right" : "text-left"} ${cls}`}
    >
      {children}
    </th>
  );
}
function Td({
  children,
  right,
  cls = "",
}: {
  children: React.ReactNode;
  right?: boolean;
  cls?: string;
}) {
  return (
    <td
      className={`whitespace-nowrap px-3 py-1.5 print:px-1.5 print:py-0.5 ${right ? "text-right tabular-nums" : "text-left"} ${cls}`}
    >
      {children}
    </td>
  );
}
