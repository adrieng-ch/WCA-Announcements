"use client";

import { useEffect, useMemo, useState } from "react";
import { NON_SIMULTANEOUS_ID } from "@/components/WrapUp";
import { deltaLabel, fmtDay, fmtHM } from "@/lib/format";
import { linesOf, ms } from "@/lib/reportLines";
import type { NonSimultaneousStart, ReportActivity } from "@/lib/types";

// The report as a picture: one competition day at a time, one lane per
// stage, the plan as an outline over what actually ran (coloured by how late
// it started). Drift piling up, lunch soaking it up, and split rounds whose
// stages didn't start together are what a table hides and this shows.
// Frontend only: everything comes from the report. Clicking a block opens
// its lines below (with adjust / note) via `detail`.

const LABEL_W = 120; // px, the sticky stage-name column
const HEADER_H = 22;
const LANE_H = 56;
const PX_PER_HOUR = 120; // on screen; print fits the page width instead

interface Block {
  key: string;
  label: string;
  day: number;
  ps: number;
  pe: number;
  as: number | null;
  ae: number | null;
  running: boolean;
  /** start delay in minutes (positive = late) */
  delta: number | null;
  brk: boolean;
  derived: boolean;
  notes: number;
  acts: ReportActivity[];
}

function blockOf(key: string, acts: ReportActivity[], now: number): Block {
  const first = acts[0];
  const min = (xs: number[]) => (xs.length ? Math.min(...xs) : null);
  const max = (xs: number[]) => (xs.length ? Math.max(...xs) : null);
  const ps = min(acts.map((a) => ms(a.scheduled_start_utc)))!;
  const pe = max(acts.map((a) => ms(a.scheduled_end_utc)))!;
  const as = min(
    acts.flatMap((a) => (a.actual_start_utc ? [ms(a.actual_start_utc)] : [])),
  );
  // started but not ended: still on, drawn up to now
  const running = acts.some(
    (a) => a.still_running || (a.actual_start_utc && !a.actual_end_utc),
  );
  const ae = running
    ? now
    : max(
        acts.flatMap((a) => (a.actual_end_utc ? [ms(a.actual_end_utc)] : [])),
      );
  return {
    key,
    label:
      acts.length > 1 || first.group_number == null
        ? first.group_number != null
          ? first.round_name
          : first.name
        : `${first.round_name} G${first.group_number}`,
    day: first.day_number,
    ps,
    pe,
    as,
    ae,
    running,
    delta: as != null ? Math.round((as - ps) / 60000) : null,
    brk: !first.is_round,
    derived: first.derived,
    notes: acts.filter((a) => a.note).length,
    acts,
  };
}

/** ms since the last local hour boundary (venue tz) */
function pastLocalHour(t: number, tz: string): number {
  try {
    const p = new Intl.DateTimeFormat("en-GB", {
      minute: "2-digit",
      second: "2-digit",
      timeZone: tz,
    }).formatToParts(new Date(t));
    const get = (k: string) => Number(p.find((x) => x.type === k)?.value ?? 0);
    return (get("minute") * 60 + get("second")) * 1000 + (t % 1000);
  } catch {
    return t % 3_600_000;
  }
}

const tone = (b: Block) =>
  b.brk
    ? "tl-hatch bg-slate-300 text-slate-800 dark:bg-slate-600 dark:text-slate-100"
    : b.delta == null || b.delta <= 5
      ? "bg-emerald-500 text-white dark:bg-emerald-600"
      : b.delta <= 15
        ? "bg-amber-400 text-amber-950 dark:bg-amber-500"
        : "bg-red-500 text-white dark:bg-red-600";

export function Timeline({
  rooms,
  activities,
  slots,
  tz,
  live,
  view,
  detail,
}: {
  rooms: string[];
  activities: ReportActivity[];
  slots: NonSimultaneousStart[];
  tz: string;
  /** the competition isn't over: draw a "now" line, extend running blocks */
  live: boolean;
  view: "rounds" | "groups";
  /** the editable lines of a clicked block */
  detail: (acts: ReportActivity[]) => React.ReactNode;
}) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!live) return;
    const t = setInterval(() => setNow(Date.now()), 30_000);
    return () => clearInterval(t);
  }, [live]);

  const blocks = useMemo(() => {
    const byRoom = new Map<string, Block[]>();
    for (const r of rooms) {
      const rows = activities.filter((a) => a.room === r);
      byRoom.set(
        r,
        (view === "groups" ? rows.map((a) => ({ a })) : linesOf(rows)).map(
          (l) =>
            "groups" in l
              ? blockOf(`${r}|${l.key}`, l.groups, now)
              : blockOf(`${r}|${l.a.activity_id}`, [l.a], now),
        ),
      );
    }
    return byRoom;
  }, [rooms, activities, view, now]);

  const days = useMemo(
    () =>
      [...new Set(activities.map((a) => a.day_number))]
        .filter((d) => d > 0)
        .sort((a, b) => a - b),
    [activities],
  );

  const all = [...blocks.values()].flat();
  const windowOf = (d: number) => {
    const bs = all.filter((b) => b.day === d);
    const lo = Math.min(
      ...bs.flatMap((b) => (b.as != null ? [b.ps, b.as] : [b.ps])),
    );
    const hi = Math.max(
      ...bs.flatMap((b) => (b.ae != null ? [b.pe, b.ae] : [b.pe])),
    );
    const from = lo - pastLocalHour(lo, tz);
    const past = pastLocalHour(hi, tz);
    return { from, to: past ? hi - past + 3_600_000 : hi };
  };

  // default: the day that's on now, else the first
  const [day, setDay] = useState<number | null>(null);
  const today =
    days.find((d) => {
      const w = windowOf(d);
      return live && now >= w.from && now <= w.to;
    }) ?? days[0];
  const shown = day ?? today;

  const [sel, setSel] = useState<string | null>(null);
  const selected = sel ? all.find((b) => b.key === sel) : undefined;

  if (days.length === 0) return null;

  return (
    <section className="print-sheet mb-4 rounded-xl border border-neutral-300 bg-white [print-color-adjust:exact] dark:border-neutral-700 dark:bg-neutral-900 print:border-0">
      <div className="flex flex-wrap items-center gap-2 border-b border-neutral-200 px-4 py-2.5 print:hidden dark:border-neutral-800">
        <span className="mr-1 text-sm font-semibold">Timeline</span>
        {days.map((d) => (
          <button
            key={d}
            onClick={() => {
              setDay(d);
              setSel(null);
            }}
            aria-pressed={d === shown}
            className={`rounded-md px-2.5 py-1 text-sm ${
              d === shown
                ? "bg-neutral-200 font-semibold dark:bg-neutral-800"
                : "text-blue-600 hover:bg-neutral-100 dark:text-blue-400 dark:hover:bg-neutral-800"
            }`}
          >
            Day {d}
            <span className="ml-1 font-normal text-neutral-500">
              {fmtDay(new Date(windowOf(d).from).toISOString(), tz)}
            </span>
          </button>
        ))}
        <Legend />
      </div>

      {days.map((d, i) => (
        <DayChart
          key={d}
          day={d}
          hidden={d !== shown}
          pageBreak={i > 0}
          window={windowOf(d)}
          rooms={rooms}
          blocks={blocks}
          slots={slots.filter((s) => s.day_number === d)}
          acts={activities}
          tz={tz}
          now={live ? now : null}
          sel={sel}
          onSelect={(k) => setSel((cur) => (cur === k ? null : k))}
        />
      ))}

      {selected && selected.day === shown && (
        <div className="border-t border-neutral-200 print:hidden dark:border-neutral-800">
          <div className="flex items-baseline justify-between gap-3 px-4 pt-3 text-sm">
            <span>
              <b>{selected.label}</b>{" "}
              <span className="text-neutral-500">
                · {selected.acts[0].room}
                {selected.derived &&
                  " · venue-wide break, timed from this stage's rounds"}
              </span>
            </span>
            <button
              onClick={() => setSel(null)}
              className="text-neutral-500 hover:text-neutral-800 dark:hover:text-neutral-200"
              aria-label="close"
            >
              ✕
            </button>
          </div>
          {detail(selected.acts)}
        </div>
      )}
    </section>
  );
}

function DayChart({
  day,
  hidden,
  pageBreak,
  window: w,
  rooms,
  blocks,
  slots,
  acts,
  tz,
  now,
  sel,
  onSelect,
}: {
  day: number;
  hidden: boolean;
  pageBreak: boolean;
  window: { from: number; to: number };
  rooms: string[];
  blocks: Map<string, Block[]>;
  slots: NonSimultaneousStart[];
  acts: ReportActivity[];
  tz: string;
  now: number | null;
  sel: string | null;
  onSelect: (key: string) => void;
}) {
  const span = w.to - w.from;
  const pct = (t: number) => `${((t - w.from) / span) * 100}%`;
  const wid = (a: number, b: number) => `${(Math.max(b - a, 0) / span) * 100}%`;
  const hours: number[] = [];
  for (let t = w.from; t <= w.to; t += 3_600_000) hours.push(t);
  const iso = (t: number) => new Date(t).toISOString();
  const hm = (t: number) => fmtHM(iso(t), tz);

  // non-simultaneous starts: a red band from the first stage's start to the
  // last's, across the lanes involved
  const byId = new Map(acts.map((a) => [a.activity_id, a]));
  const bands = slots.flatMap((s) => {
    const st = s.stages
      .map((x) => ({ x, a: byId.get(x.activity_id) }))
      .filter((y) => y.a?.actual_start_utc);
    if (st.length < 2) return [];
    const ts = st.map((y) => ms(y.a!.actual_start_utc!));
    const lanes = st.map((y) => rooms.indexOf(y.x.room)).filter((i) => i >= 0);
    return [
      {
        key: `${s.round_code}-${s.scheduled_start_hm}`,
        from: Math.min(...ts),
        to: Math.max(...ts),
        top: Math.min(...lanes),
        bottom: Math.max(...lanes),
        s,
      },
    ];
  });

  return (
    <div
      className={`${hidden ? "hidden print:block" : ""} ${pageBreak ? "print:break-before-page" : ""}`}
    >
      <h3 className="hidden px-1 pb-1 text-[12px] font-semibold print:block">
        Day {day} · {fmtDay(iso(w.from), tz)} · timeline
      </h3>
      <div className="overflow-x-auto print:overflow-visible">
        <div
          className="relative print:min-w-0!"
          style={{ minWidth: LABEL_W + (span / 3_600_000) * PX_PER_HOUR }}
        >
          {/* hour ruler */}
          <div className="flex" style={{ height: HEADER_H }}>
            <div
              className="sticky left-0 z-10 shrink-0 bg-white dark:bg-neutral-900"
              style={{ width: LABEL_W }}
            />
            <div className="relative flex-1 text-[10.5px] text-neutral-500">
              {hours.map((t) => (
                <span
                  key={t}
                  className="absolute top-1 -translate-x-1/2 tabular-nums first:translate-x-0"
                  style={{ left: pct(t) }}
                >
                  {t < w.to ? hm(t) : ""}
                </span>
              ))}
            </div>
          </div>

          {rooms.map((r) => (
            <div
              key={r}
              className="flex border-t border-neutral-200 dark:border-neutral-800"
              style={{ height: LANE_H }}
            >
              <div
                className="sticky left-0 z-10 flex shrink-0 items-center bg-white px-3 text-[12.5px] font-semibold dark:bg-neutral-900"
                style={{ width: LABEL_W }}
                title={r}
              >
                <span className="truncate">{r}</span>
              </div>
              <div className="relative flex-1">
                {/* gridlines */}
                {hours.map((t) => (
                  <span
                    key={t}
                    className="absolute inset-y-0 border-l border-neutral-100 dark:border-neutral-800/70"
                    style={{ left: pct(t) }}
                  />
                ))}
                {!(blocks.get(r) ?? []).some((b) => b.day === day) && (
                  <span className="sticky left-3 top-0 inline-block pt-5 pl-3 text-[11.5px] text-neutral-400 italic">
                    nothing scheduled this day
                  </span>
                )}
                {(blocks.get(r) ?? [])
                  .filter((b) => b.day === day)
                  .map((b) => (
                    <BlockBars
                      key={b.key}
                      b={b}
                      left={pct}
                      width={wid}
                      hm={hm}
                      selected={sel === b.key}
                      onClick={() => onSelect(b.key)}
                    />
                  ))}
              </div>
            </div>
          ))}

          {/* overlays across the lanes: non-simultaneous bands, now */}
          <div
            className="pointer-events-none absolute bottom-0 right-0"
            style={{ left: LABEL_W, top: HEADER_H }}
          >
            {bands.map((bd) => (
              <a
                key={bd.key}
                href={`#${NON_SIMULTANEOUS_ID}`}
                onClick={(e) => {
                  e.preventDefault();
                  document
                    .getElementById(NON_SIMULTANEOUS_ID)
                    ?.scrollIntoView({ behavior: "smooth", block: "start" });
                }}
                className={`pointer-events-auto absolute border-x-2 border-red-500 print:pointer-events-none ${
                  // a long gap would wash the whole day pink: edges only
                  bd.to - bd.from > 30 * 60_000 ? "" : "bg-red-500/15"
                }`}
                style={{
                  left: pct(bd.from),
                  width: `max(${wid(bd.from, bd.to)}, 3px)`,
                  top: bd.top * LANE_H + 2,
                  height: (bd.bottom - bd.top + 1) * LANE_H - 4,
                }}
                title={`${bd.s.round_name}: stages started ${bd.s.spread_min} min apart (${bd.s.stages
                  .map((x) => `${x.room} ${x.actual_start_hm}`)
                  .join(", ")})`}
              >
                <span className="absolute -top-0.5 left-1 whitespace-nowrap rounded bg-red-600 px-1 text-[10px] font-semibold leading-4 text-white">
                  {deltaLabel(Math.round(bd.s.spread_min)).text.replace(
                    "+",
                    "",
                  )}{" "}
                  apart
                </span>
              </a>
            ))}
            {now != null && now >= w.from && now <= w.to && (
              <span
                className="absolute inset-y-0 border-l-2 border-blue-600 print:hidden"
                style={{ left: pct(now) }}
              >
                <span className="absolute -top-[18px] -translate-x-1/2 rounded bg-blue-600 px-1 text-[10px] font-semibold leading-4 text-white">
                  now
                </span>
              </span>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}

function BlockBars({
  b,
  left,
  width,
  hm,
  selected,
  onClick,
}: {
  b: Block;
  left: (t: number) => string;
  width: (a: number, b: number) => string;
  hm: (t: number) => string;
  selected: boolean;
  onClick: () => void;
}) {
  const ran = b.as != null && b.ae != null;
  const dl = deltaLabel(b.delta);
  const title = [
    `${b.label} (${b.acts[0].room})`,
    `planned ${hm(b.ps)}–${hm(b.pe)}`,
    ran
      ? `actual ${hm(b.as!)}–${b.running ? "now" : hm(b.ae!)}${b.brk ? "" : `, started ${dl.text}`}`
      : b.brk
        ? "no recorded times"
        : "not run",
    ...b.acts.filter((a) => a.note).map((a) => `📝 ${a.note}`),
  ].join("\n");
  const ring = selected
    ? "ring-2 ring-blue-600 ring-offset-1 dark:ring-offset-neutral-900"
    : "";
  return (
    <>
      <button
        onClick={onClick}
        title={title}
        className={`absolute top-1.5 h-4 overflow-hidden rounded-sm border px-1 text-left text-[10px] leading-[14px] whitespace-nowrap ${
          b.brk
            ? "tl-hatch border-slate-300 text-neutral-500 dark:border-slate-600"
            : "border-neutral-400 bg-neutral-50 text-neutral-600 dark:border-neutral-500 dark:bg-neutral-800 dark:text-neutral-300"
        } ${ran ? "" : "border-dashed opacity-70"} ${ring}`}
        style={{ left: left(b.ps), width: width(b.ps, b.pe) }}
      >
        {b.label}
      </button>
      {ran && (
        <button
          onClick={onClick}
          title={title}
          className={`absolute top-7 h-5.5 overflow-hidden rounded-sm px-1 text-left text-[10.5px] leading-[22px] font-semibold whitespace-nowrap ${tone(b)} ${
            b.derived ? "opacity-60" : ""
          } ${b.running ? "tl-running" : ""} ${ring}`}
          style={{
            left: left(b.as!),
            width: `max(${width(b.as!, b.ae!)}, 3px)`,
          }}
        >
          {!b.brk && b.delta != null && Math.abs(b.delta) >= 1 && dl.text}
          {b.notes > 0 && <span className="ml-1">📝</span>}
        </button>
      )}
    </>
  );
}

function Legend() {
  const sw = "inline-block h-2.5 w-4 rounded-sm align-middle";
  return (
    <span className="ml-auto flex flex-wrap items-center gap-x-3 gap-y-1 text-[11.5px] text-neutral-500">
      <span>
        <span
          className={`${sw} border border-neutral-400 bg-neutral-50 dark:bg-neutral-800`}
        />{" "}
        planned
      </span>
      <span>
        <span className={`${sw} bg-emerald-500`} /> on time
      </span>
      <span>
        <span className={`${sw} bg-amber-400`} /> 5+ min late
      </span>
      <span>
        <span className={`${sw} bg-red-500`} /> 15+ late
      </span>
      <span>
        <span className={`${sw} tl-hatch bg-slate-300 dark:bg-slate-600`} />{" "}
        break
      </span>
      <span>
        <span className={`${sw} border-x-2 border-red-500 bg-red-500/15`} /> not
        started together
      </span>
    </span>
  );
}
