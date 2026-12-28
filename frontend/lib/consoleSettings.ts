"use client";

import { useCallback, useEffect, useState } from "react";

// Per-device console preferences (an operator's own tablet or laptop), kept
// in this browser only: never shared, never needed for the console to work.
// Every read/write tolerates storage being unavailable (private windows,
// blocked site data) and falls back to the defaults.

export interface ConsoleSettings {
  /** bigger Advance/Revert buttons, for tablets */
  large: boolean;
  /** a short tone on this device's own clicks, and an alert when another
   * stage started a parallel group 3+ min ago */
  sound: boolean;
  /** hide notes, sync hints and tips: just the stage and its buttons */
  compact: boolean;
  /** stages shown on this device (room ids); null = all. Per competition. */
  stages: number[] | null;
}

const defaults: ConsoleSettings = {
  large: false,
  sound: false,
  compact: false,
  stages: null,
};

const GENERAL = "console-settings:v1";
const stagesKey = (compId: string) => `console-stages:v1:${compId}`;

function read<T>(key: string): T | null {
  try {
    const raw = localStorage.getItem(key);
    return raw ? (JSON.parse(raw) as T) : null;
  } catch {
    return null;
  }
}

function write(key: string, value: unknown) {
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, JSON.stringify(value));
  } catch {
    /* storage unavailable: the setting just won't persist */
  }
}

export function useConsoleSettings(
  compId: string,
): [ConsoleSettings, (patch: Partial<ConsoleSettings>) => void] {
  const [s, setS] = useState<ConsoleSettings>(defaults);

  // after mount only: the server render has no storage
  useEffect(() => {
    const general = read<Partial<ConsoleSettings>>(GENERAL) ?? {};
    const stages = read<number[]>(stagesKey(compId));
    // eslint-disable-next-line react-hooks/set-state-in-effect -- storage only exists after hydration
    setS({
      large: !!general.large,
      sound: !!general.sound,
      compact: !!general.compact,
      stages: Array.isArray(stages) ? stages : null,
    });
  }, [compId]);

  const update = useCallback(
    (patch: Partial<ConsoleSettings>) =>
      setS((cur) => {
        const next = { ...cur, ...patch };
        write(GENERAL, {
          large: next.large,
          sound: next.sound,
          compact: next.compact,
        });
        if ("stages" in patch) write(stagesKey(compId), next.stages);
        return next;
      }),
    [compId],
  );

  return [s, update];
}

// ---- sound: tiny WebAudio tones, no audio files ----

let ctx: AudioContext | null = null;

/** "ok": one short soft tone; "alert": three higher beeps. Silently does
 * nothing where audio isn't available or not yet allowed by the browser
 * (it is once the operator has clicked anything on the page). */
export function beep(kind: "ok" | "alert") {
  try {
    ctx ??= new AudioContext();
    if (ctx.state === "suspended") void ctx.resume();
    const tones = kind === "ok" ? [660] : [880, 880, 880];
    tones.forEach((freq, i) => {
      const t0 = ctx!.currentTime + i * 0.22;
      const osc = ctx!.createOscillator();
      const gain = ctx!.createGain();
      osc.frequency.value = freq;
      gain.gain.setValueAtTime(0.0001, t0);
      gain.gain.exponentialRampToValueAtTime(0.25, t0 + 0.02);
      gain.gain.exponentialRampToValueAtTime(0.0001, t0 + 0.16);
      osc.connect(gain).connect(ctx!.destination);
      osc.start(t0);
      osc.stop(t0 + 0.18);
    });
  } catch {
    /* no audio: fine */
  }
}
