// Browser-side API client. Everything is same-origin -- the Next /api proxy
// forwards to the Go service.

import type { Competition, FullState, Report, RoomView, Session } from "./types";

async function get<T>(path: string): Promise<T> {
  const res = await fetch(path, { credentials: "same-origin" });
  if (!res.ok) throw new Error(`${path} -> HTTP ${res.status}`);
  return res.json() as Promise<T>;
}

export const getSession = () => get<Session>("/api/session");
export const getState = () => get<FullState>("/api/state");
export const getReport = () => get<Report>("/api/report");

export const getRoomState = (roomId: number) =>
  get<{ competition_id: string; timezone: string; schedule_errors: unknown[]; room: RoomView }>(
    `/api/state/${roomId}`,
  );

export async function searchCompetitions(q: string): Promise<Competition[]> {
  const res = await fetch(`/api/competitions?q=${encodeURIComponent(q)}`, { credentials: "same-origin" });
  const body = await res.json();
  return (body.competitions ?? []) as Competition[];
}

export async function managedCompetitions(): Promise<{ competitions: Competition[]; error?: string }> {
  const res = await fetch("/api/competitions", { credentials: "same-origin" });
  const body = await res.json();
  if (!res.ok) return { competitions: [], error: body.error ?? `HTTP ${res.status}` };
  return { competitions: body.competitions ?? [] };
}

export async function roomAction(
  roomId: number,
  action: "advance" | "finish" | "revert",
): Promise<Record<string, unknown>> {
  const res = await fetch(`/api/rooms/${roomId}/${action}`, {
    method: "POST",
    credentials: "same-origin",
  });
  const body = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error((body as { error?: string }).error ?? `HTTP ${res.status}`);
  return body as Record<string, unknown>;
}

export async function setupCompetition(competitionId: string): Promise<{
  ok: boolean;
  competition_id: string;
  rooms: string[];
  schedule_errors: unknown[] | null;
  error?: string;
}> {
  const res = await fetch("/api/setup", {
    method: "POST",
    credentials: "same-origin",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ competition_id: competitionId }),
  });
  const body = await res.json();
  if (!res.ok || !body.ok) throw new Error(body.error ?? `HTTP ${res.status}`);
  return body;
}
