// Browser-side API client. Everything is same-origin -- the Next /api proxy
// forwards to the Go service.

import type {
  Competition,
  FullState,
  Report,
  RoomView,
  Session,
} from "./types";

async function get<T>(path: string): Promise<T> {
  const res = await fetch(path, { credentials: "same-origin" });
  if (!res.ok) throw new Error(`${path} -> HTTP ${res.status}`);
  return res.json() as Promise<T>;
}

export const getSession = () => get<Session>("/api/session");
export const getState = () => get<FullState>("/api/state");
export const getReport = () => get<Report>("/api/report");

export const getRoomState = (roomId: number) =>
  get<{
    competition_id: string;
    timezone: string;
    schedule_errors: unknown[];
    room: RoomView;
  }>(`/api/state/${roomId}`);

export async function searchCompetitions(q: string): Promise<Competition[]> {
  const res = await fetch(`/api/competitions?q=${encodeURIComponent(q)}`, {
    credentials: "same-origin",
  });
  const body = await res.json();
  return (body.competitions ?? []) as Competition[];
}

export async function managedCompetitions(): Promise<{
  competitions: Competition[];
  error?: string;
}> {
  const res = await fetch("/api/competitions", { credentials: "same-origin" });
  const body = await res.json();
  if (!res.ok)
    return { competitions: [], error: body.error ?? `HTTP ${res.status}` };
  return { competitions: body.competitions ?? [] };
}

export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
  }
}

export async function roomAction(
  roomId: number,
  action:
    | "advance"
    | "finish"
    | "revert"
    | "timer_start"
    | "timer_clear"
    | "day_end"
    | "day_start",
  expectedCurrentId: number,
): Promise<Record<string, unknown>> {
  const res = await fetch(`/api/rooms/${roomId}/${action}`, {
    method: "POST",
    credentials: "same-origin",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ expected_current_id: expectedCurrentId }),
  });
  const body = await res.json().catch(() => ({}));
  if (!res.ok)
    throw new ApiError(
      (body as { error?: string }).error ?? `HTTP ${res.status}`,
      res.status,
    );
  return body as Record<string, unknown>;
}

export async function adjustTimes(
  activityId: number,
  actualStart: string | null,
  actualEnd: string | null,
): Promise<Record<string, unknown>> {
  const res = await fetch(`/api/activities/${activityId}/times`, {
    method: "PATCH",
    credentials: "same-origin",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ actual_start: actualStart, actual_end: actualEnd }),
  });
  const body = await res.json().catch(() => ({}));
  if (!res.ok)
    throw new ApiError(
      (body as { error?: string }).error ?? `HTTP ${res.status}`,
      res.status,
    );
  return body as Record<string, unknown>;
}

export async function adjustDayMark(
  roomId: number,
  occurredAt: string,
): Promise<Record<string, unknown>> {
  const res = await fetch(`/api/rooms/${roomId}/day-mark`, {
    method: "PATCH",
    credentials: "same-origin",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ occurred_at: occurredAt }),
  });
  const body = await res.json().catch(() => ({}));
  if (!res.ok)
    throw new ApiError(
      (body as { error?: string }).error ?? `HTTP ${res.status}`,
      res.status,
    );
  return body as Record<string, unknown>;
}

export interface ReconcileResult {
  added: number;
  updated: number;
  removed: number;
  orphaned: number;
  new_rooms: number;
  schedule_errors: unknown[];
}

export async function reconcile(): Promise<ReconcileResult> {
  const res = await fetch("/api/reconcile", {
    method: "POST",
    credentials: "same-origin",
  });
  const body = await res.json();
  if (!res.ok || !body.ok)
    throw new ApiError(body.error ?? `HTTP ${res.status}`, res.status);
  return body as ReconcileResult;
}

export async function setupCompetition(
  competitionId: string,
  force = false,
): Promise<{
  ok: boolean;
  competition_id: string;
  rooms: string[];
  schedule_errors: unknown[] | null;
  error?: string;
}> {
  const res = await fetch(`/api/setup${force ? "?force=true" : ""}`, {
    method: "POST",
    credentials: "same-origin",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ competition_id: competitionId }),
  });
  const body = await res.json();
  if (!res.ok || !body.ok)
    throw new ApiError(body.error ?? `HTTP ${res.status}`, res.status);
  return body;
}
