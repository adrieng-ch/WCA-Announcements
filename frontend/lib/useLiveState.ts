"use client";

import { useEffect, useRef, useState } from "react";
import { getState } from "./api";
import type { FullState } from "./types";

type Status = "connecting" | "live" | "reconnecting";

/**
 * Subscribes to one competition's SSE stream and re-renders on every push,
 * plus a 10s tick so relative "running Xm" labels stay fresh while nothing
 * is advancing.
 */
export function useLiveState(compId: string): {
  state: FullState | null;
  status: Status;
} {
  const [state, setState] = useState<FullState | null>(null);
  const [status, setStatus] = useState<Status>("connecting");
  const latest = useRef<FullState | null>(null);
  const [, force] = useState(0);

  useEffect(() => {
    let es: EventSource | null = null;
    let stopped = false;

    // A plain fetch first: the page fills in right away, and still loads
    // where something on the network blocks the event stream.
    getState(compId)
      .then((s) => {
        if (!stopped && !latest.current) {
          latest.current = s;
          setState(s);
        }
      })
      .catch(() => {});

    const connect = () => {
      es = new EventSource(`/api/competitions/${compId}/events`);
      es.onopen = () => setStatus("live");
      es.onmessage = (ev) => {
        try {
          const parsed = JSON.parse(ev.data) as FullState;
          latest.current = parsed;
          setState(parsed);
        } catch {
          /* ignore malformed frame */
        }
      };
      es.onerror = () => {
        setStatus("reconnecting");
        es?.close();
        if (!stopped) setTimeout(connect, 2000);
      };
    };
    connect();

    const tick = setInterval(() => force((n) => n + 1), 10000);

    return () => {
      stopped = true;
      es?.close();
      clearInterval(tick);
    };
  }, [compId]);

  return { state, status };
}
