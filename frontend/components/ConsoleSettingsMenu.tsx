"use client";

import { beep, type ConsoleSettings } from "@/lib/consoleSettings";
import type { RoomView } from "@/lib/types";

// "This device" preferences for the console: which stages this operator
// runs, bigger buttons, sound, compact cards. Stored in this browser only.

export function ConsoleSettingsMenu({
  settings,
  update,
  rooms,
}: {
  settings: ConsoleSettings;
  update: (patch: Partial<ConsoleSettings>) => void;
  rooms: RoomView[];
}) {
  const shown = settings.stages;
  const toggleStage = (id: number) => {
    const all = rooms.map((r) => r.room_id);
    const cur = shown ?? all;
    const next = cur.includes(id) ? cur.filter((x) => x !== id) : [...cur, id];
    // every stage ticked (or none left) means "all": stored as null, so a
    // stage added later by a schedule sync shows up too
    update({
      stages:
        next.length === 0 || all.every((a) => next.includes(a)) ? null : next,
    });
  };

  const box = "h-4 w-4 accent-blue-600";
  return (
    <details className="relative">
      <summary className="cursor-pointer list-none text-blue-600 dark:text-blue-400">
        This device ▾
      </summary>
      <div className="absolute right-0 z-30 mt-2 w-72 rounded-lg border border-neutral-300 bg-white p-3 text-sm whitespace-normal shadow-lg dark:border-neutral-700 dark:bg-neutral-900">
        <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wide text-neutral-400">
          Stages on this device
        </div>
        <div className="mb-3 flex flex-col gap-1.5">
          {rooms.map((r) => (
            <label key={r.room_id} className="flex items-center gap-2">
              <input
                type="checkbox"
                className={box}
                checked={!shown || shown.includes(r.room_id)}
                onChange={() => toggleStage(r.room_id)}
              />
              {r.room_name}
            </label>
          ))}
        </div>

        <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wide text-neutral-400">
          Display
        </div>
        <div className="flex flex-col gap-1.5">
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              className={box}
              checked={settings.large}
              onChange={(e) => update({ large: e.target.checked })}
            />
            Large buttons (tablet)
          </label>
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              className={box}
              checked={settings.compact}
              onChange={(e) => update({ compact: e.target.checked })}
            />
            Compact: hide notes and hints
          </label>
          <label className="flex items-start gap-2">
            <input
              type="checkbox"
              className={`${box} mt-0.5`}
              checked={settings.sound}
              onChange={(e) => {
                update({ sound: e.target.checked });
                if (e.target.checked) beep("ok"); // also unlocks audio
              }}
            />
            <span>
              Sound
              <span className="block text-xs text-neutral-500">
                a tone on your clicks; an alert when another stage started a
                parallel group 3+ min ago
              </span>
            </span>
          </label>
        </div>
        <p className="mt-3 text-xs text-neutral-500">
          Saved in this browser only.
        </p>
      </div>
    </details>
  );
}
