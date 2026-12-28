"use client";

import { useEffect, useState } from "react";

// FMC's writing time is a fixed 60 minutes; the console starts the clock
// manually (never implied by advance), the public display just renders it.
export const FMC_TIMER_MIN = 60;

/** Ticks once a second while a manually-started countdown is running.
 *  Returns null when there's nothing to count down. */
export function useCountdown(startedAt: string | null, durationMin: number) {
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    if (!startedAt) return;
    // `now` may be stale by however long the page was already open before
    // the timer started (it's only seeded once, at mount) -- resync
    // immediately instead of waiting a full second for the first tick.
    // eslint-disable-next-line react-hooks/set-state-in-effect -- deliberate one-off resync
    setNow(Date.now());
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [startedAt]);

  if (!startedAt) return null;
  const end = new Date(startedAt).getTime() + durationMin * 60000;
  const remainingSec = Math.max(0, Math.round((end - now) / 1000));
  const m = Math.floor(remainingSec / 60);
  const s = remainingSec % 60;
  return {
    remainingSec,
    expired: remainingSec <= 0,
    text: `${m}:${String(s).padStart(2, "0")}`,
  };
}
