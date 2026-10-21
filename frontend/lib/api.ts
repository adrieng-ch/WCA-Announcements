// Browser-side API client. Everything is same-origin -- the Next /api proxy
// forwards to the Go service. Every call scoped to one competition takes its
// id as the first argument, since several competitions can be loaded at
// once (see backend/internal/store's doc comment).

import type {
  Cleanup,
  Competition,
  CompetitionSession,
  FullState,
  LocalCompetition,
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
export const getCompetitionSession = (compId: string) =>
  get<CompetitionSession>(`/api/competitions/${compId}/session`);
export const getState = (compId: string) =>
  get<FullState>(`/api/competitions/${compId}/state`);
export const getReport = (compId: string) =>
  get<Report>(`/api/competitions/${compId}/report`);
export const getCleanup = (compId: string) =>
  get<Cleanup>(`/api/competitions/${compId}/cleanup`);

export const getRoomState = (compId: string, roomId: number) =>
  get<{
    competition_id: string;
    timezone: string;
    schedule_errors: unknown[];
    room: RoomView;
  }>(`/api/competitions/${compId}/state/${roomId}`);

// Every competition ever loaded on this server -- active and history alike.
export async function listLocalCompetitions(): Promise<LocalCompetition[]> {
  const res = await fetch("/api/competitions/local", {
    credentials: "same-origin",
  });
  const body = await res.json();
  return (body.competitions ?? []) as LocalCompetition[];
}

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
  compId: string,
  roomId: number,
  action:
    | "advance"
    | "finish"
    | "revert"
    | "timer_start"
    | "timer_clear"
    | "timer_resume"
    | "day_end"
    | "day_start",
  expectedCurrentId: number,
): Promise<Record<string, unknown>> {
  const res = await fetch(
    `/api/competitions/${compId}/rooms/${roomId}/${action}`,
    {
      method: "POST",
      credentials: "same-origin",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ expected_current_id: expectedCurrentId }),
    },
  );
  const body = await res.json().catch(() => ({}));
  if (!res.ok)
    throw new ApiError(
      (body as { error?: string }).error ?? `HTTP ${res.status}`,
      res.status,
    );
  return body as Record<string, unknown>;
}

export async function adjustTimes(
  compId: string,
  activityId: number,
  actualStart: string | null,
  actualEnd: string | null,
): Promise<Record<string, unknown>> {
  const res = await fetch(
    `/api/competitions/${compId}/activities/${activityId}/times`,
    {
      method: "PATCH",
      credentials: "same-origin",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({
        actual_start: actualStart,
        actual_end: actualEnd,
      }),
    },
  );
  const body = await res.json().catch(() => ({}));
  if (!res.ok)
    throw new ApiError(
      (body as { error?: string }).error ?? `HTTP ${res.status}`,
      res.status,
    );
  return body as Record<string, unknown>;
}

// Free-text note on a schedule line, e.g. why it ran late; "" removes it.
export async function setNote(
  compId: string,
  activityId: number,
  note: string,
): Promise<void> {
  const res = await fetch(
    `/api/competitions/${compId}/activities/${activityId}/note`,
    {
      method: "PUT",
      credentials: "same-origin",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ note }),
    },
  );
  const body = await res.json().catch(() => ({}));
  if (!res.ok)
    throw new ApiError(
      (body as { error?: string }).error ?? `HTTP ${res.status}`,
      res.status,
    );
}

// Mark a cleanup item as checked: keeps its recorded times, never flagged again.
export async function resolveCleanup(
  compId: string,
  activityId: number,
): Promise<void> {
  const res = await fetch(
    `/api/competitions/${compId}/activities/${activityId}/resolve`,
    { method: "POST", credentials: "same-origin" },
  );
  const body = await res.json().catch(() => ({}));
  if (!res.ok)
    throw new ApiError(
      (body as { error?: string }).error ?? `HTTP ${res.status}`,
      res.status,
    );
}

// Reopen a resolved cleanup item: it's flagged (and fixable) again.
export async function unresolveCleanup(
  compId: string,
  activityId: number,
): Promise<void> {
  const res = await fetch(
    `/api/competitions/${compId}/activities/${activityId}/unresolve`,
    { method: "POST", credentials: "same-origin" },
  );
  const body = await res.json().catch(() => ({}));
  if (!res.ok)
    throw new ApiError(
      (body as { error?: string }).error ?? `HTTP ${res.status}`,
      res.status,
    );
}

export async function adjustDayMark(
  compId: string,
  roomId: number,
  occurredAt: string,
): Promise<Record<string, unknown>> {
  const res = await fetch(
    `/api/competitions/${compId}/rooms/${roomId}/day-mark`,
    {
      method: "PATCH",
      credentials: "same-origin",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ occurred_at: occurredAt }),
    },
  );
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

export async function reconcile(compId: string): Promise<ReconcileResult> {
  const res = await fetch(`/api/competitions/${compId}/reconcile`, {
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
  const res = await fetch(
    `/api/competitions/${competitionId}/setup${force ? "?force=true" : ""}`,
    {
      method: "POST",
      credentials: "same-origin",
    },
  );
  const body = await res.json();
  if (!res.ok || !body.ok)
    throw new ApiError(body.error ?? `HTTP ${res.status}`, res.status);
  return body;
}

// Upload a WCIF file to WCA as the signed-in user (doesn't change our board;
// reconcile afterwards to pull it in).
export async function pushWCIF(compId: string, file: File): Promise<void> {
  const res = await fetch(`/api/competitions/${compId}/wcif`, {
    method: "POST",
    credentials: "same-origin",
    headers: { "content-type": "application/json" },
    body: await file.text(),
  });
  const body = await res.json().catch(() => ({}));
  if (!res.ok || !body.ok)
    throw new ApiError(body.error ?? `HTTP ${res.status}`, res.status);
}
