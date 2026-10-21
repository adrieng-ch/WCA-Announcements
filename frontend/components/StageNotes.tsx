"use client";

import { useState } from "react";
import { setNote } from "@/lib/api";
import type { Activity } from "@/lib/types";

// Live notes on a console card: explain a delay on the running item, or on
// the one the stage just finished (delays usually get explained after the
// fact). Same note as the report's; saving broadcasts it to every console.

function label(a: Activity): string {
  return a.group_label ? `${a.round_name} ${a.group_label}` : a.name;
}

export function StageNotes({
  compId,
  current,
  previous,
  readOnly,
}: {
  compId: string;
  current: Activity | null;
  previous: Activity | null;
  readOnly?: boolean;
}) {
  // the activity being written about: fixed when the editor opens, so a
  // stage advancing meanwhile doesn't move the note onto the next item
  const [target, setTarget] = useState<Activity | null>(null);
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");

  const targets = [
    current && { a: current, when: "now" },
    previous && { a: previous, when: "previous" },
  ].filter((t): t is { a: Activity; when: string } => Boolean(t));
  if (targets.length === 0) return null;

  const open = (a: Activity) => {
    setTarget(a);
    setText(a.note);
    setErr("");
  };

  const save = async (note: string) => {
    if (!target) return;
    setBusy(true);
    setErr("");
    try {
      await setNote(compId, target.activity_id, note);
      setTarget(null);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex flex-col gap-1 text-[12.5px]">
      {targets
        .filter(({ a }) => a.note && a.activity_id !== target?.activity_id)
        .map(({ a, when }) => (
          <div key={a.activity_id} className="italic text-neutral-500">
            📝 {when === "previous" ? `${label(a)}: ` : ""}
            {a.note}
            {!readOnly && (
              <button
                onClick={() => open(a)}
                className="ml-1.5 not-italic text-blue-600 dark:text-blue-400"
              >
                edit
              </button>
            )}
          </div>
        ))}

      {target ? (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void save(text);
          }}
          className="flex flex-wrap items-center gap-2"
        >
          <span className="text-neutral-500">
            note on <b>{label(target)}</b>
          </span>
          <input
            autoFocus
            value={text}
            onChange={(e) => setText(e.target.value)}
            maxLength={500}
            placeholder="e.g. scramblers short, started 10 min late"
            className="min-w-0 flex-1 basis-48 rounded border border-neutral-300 bg-white px-1.5 py-1 dark:border-neutral-600 dark:bg-neutral-800"
          />
          <button
            type="submit"
            disabled={busy}
            className="font-semibold text-blue-600 disabled:opacity-50 dark:text-blue-400"
          >
            {busy ? "saving…" : "save"}
          </button>
          {target.note && (
            <button
              type="button"
              onClick={() => void save("")}
              disabled={busy}
              className="text-red-600 disabled:opacity-50"
            >
              remove
            </button>
          )}
          <button
            type="button"
            onClick={() => setTarget(null)}
            className="text-neutral-500"
          >
            cancel
          </button>
        </form>
      ) : (
        !readOnly && (
          <div className="flex flex-wrap gap-x-3 text-neutral-500">
            {targets
              .filter(({ a }) => !a.note)
              .map(({ a, when }) => (
                <button
                  key={a.activity_id}
                  onClick={() => open(a)}
                  className="text-blue-600 dark:text-blue-400"
                  title={`note on ${label(a)}: explain it, e.g. why it ran late (shown in the report)`}
                >
                  {when === "previous" ? "+ note on previous" : "+ note"}
                </button>
              ))}
          </div>
        )
      )}
      {err && <div className="text-red-600">{err}</div>}
    </div>
  );
}
