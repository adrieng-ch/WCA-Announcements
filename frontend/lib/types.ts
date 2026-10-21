// Mirrors the Go DTOs (internal/engine).

export interface Activity {
  activity_id: number;
  activity_code: string;
  name: string;
  is_round: boolean;
  scheduled_start: string;
  scheduled_end: string;
  status: "pending" | "current" | "done";
  actual_start: string | null;
  actual_end: string | null;
  timer_started_at: string | null;
  timer_resumable: boolean;
  round_code: string | null;
  group_number: number | null;
  round_name: string;
  group_index?: number;
  group_count?: number;
  group_label?: string;
  /** organizer's note (why it ran late, ...); "" if none. Console only. */
  note: string;
}

export interface SiblingStatus {
  basis: "current" | "next_pending" | null;
  round_code: string | null;
  solo: boolean;
  in_sync: boolean;
  siblings: { room: string; round_code: string | null; synced: boolean }[];
  waiting_on: string[];
  started_without_us: string[];
  // running late: a sibling already started this stage's next round
  next_started: {
    round_code: string;
    round_name: string;
    rooms: string[];
  } | null;
}

export interface Assignee {
  name: string;
  station: number | null;
}

export interface Assignments {
  competitors: Assignee[];
  scramblers: Assignee[];
  runners: Assignee[];
}

export interface RoomView {
  room_id: number;
  room_name: string;
  current: Activity | null;
  /** the last round this stage finished; null before the first finish */
  previous: Activity | null;
  next_up: Activity[];
  counts: { done: number; pending: number };
  can_revert: boolean;
  sibling_status: SiblingStatus;
  assignments: Assignments | null;
  day_ended: boolean;
  day_ended_at?: string;
  ended_day_number?: number;
  next_day_number?: number;
  next_other: OtherActivity | null;
  concurrent_others: OtherActivity[];
  /** other stages already started the split-round group this stage is about
   * to start (next_up[0]); console only */
  parallel_started?: { rooms: string[]; started_at: string } | null;
}

// A non-round schedule block (lunch, checkin, ...): informational only,
// never something the room advances/finishes through. expected_* is
// scheduled_* shifted by the room's current drift, so e.g. "Lunch" reads as
// delayed the same amount the actual rounds are running behind schedule.
export interface OtherActivity {
  activity_id: number;
  name: string;
  scheduled_start: string;
  scheduled_end: string;
  expected_start: string;
  expected_end: string;
  drift_min: number;
}

export interface Mismatch {
  round_code: string;
  local_start: string;
  rooms: string[];
}

export interface FullState {
  /** human-readable ("Swiss Nationals 2026"); the id when unknown */
  competition_name?: string;
  competition_id: string;
  timezone: string;
  schedule_errors: Mismatch[];
  generated_at: string;
  rooms: RoomView[];
}

// Global login identity -- GET /api/session. Not scoped to any competition.
export interface Session {
  wca_configured: boolean;
  wca_origin: string;
  logged_in: boolean;
  user: { id: number; name: string; wca_id: string; avatar: string } | null;
}

// GET /api/competitions/{compId}/session -- identity plus whether the
// caller may run operator controls for THAT competition.
export interface CompetitionSession extends Session {
  /** may run the operator controls (delegate of this comp, or dev mode) */
  is_operator: boolean;
}

// One row from GET /api/competitions/local -- every competition ever loaded
// on this server, active or history.
export interface LocalCompetition {
  id: string;
  name: string;
  timezone: string;
  room_count: number;
  active: boolean;
  created_at: string;
  updated_at: string;
}

export interface Competition {
  id: string;
  name: string;
  start_date: string;
  end_date: string;
  city: string;
  country: string;
}

export interface Stats {
  n: number;
  mean_min: number;
  median_min: number;
  min_min: number;
  max_min: number;
}

export interface ReportActivity {
  activity_id: number;
  room: string;
  activity_code: string;
  event_id?: string;
  name: string;
  round_code: string | null;
  group_number: number | null;
  round_name: string;
  is_round: boolean;
  /** a venue-wide break shown on another stage, timed from its rounds; not stored, not adjustable */
  derived: boolean;
  /** organizer's explanation for this line ("" = none) */
  note: string;
  note_by?: string;
  status: string;
  ran: boolean;
  still_running: boolean;
  scheduled_start_local: string;
  actual_start_local: string | null;
  scheduled_end_local: string;
  actual_end_local: string | null;
  scheduled_start_utc: string;
  scheduled_end_utc: string;
  actual_start_utc: string | null;
  actual_end_utc: string | null;
  day_number: number;
  scheduled_start_hm: string;
  actual_start_day: number;
  actual_start_hm: string | null;
  scheduled_end_hm: string;
  actual_end_day: number;
  actual_end_hm: string | null;
  start_delta_min: number | null;
  end_delta_min: number | null;
  planned_duration_min: number | null;
  actual_duration_min: number | null;
  duration_delta_min: number | null;
}

export interface RoomSummary {
  room: string;
  activities: number;
  ran: number;
  not_run: number;
  planned_window_min: number | null;
  actual_window_min: number | null;
  start_delta: Stats | null;
  duration_delta: Stats | null;
}

export interface Report {
  competition_id: string;
  competition_name?: string;
  timezone: string;
  generated_at: string;
  complete: boolean;
  rooms: RoomSummary[];
  overall: {
    activities: number;
    ran: number;
    not_run: number;
    still_running: number;
    start_delta: Stats | null;
    biggest_slip: {
      room: string;
      name: string;
      started_late_min: number;
    } | null;
  };
  activities: ReportActivity[];
  /** split rounds whose parallel groups started >3 min apart, for the
   * delegate report; [] when every one started together */
  non_simultaneous_starts?: NonSimultaneousStart[];
  operator_log: {
    room: string;
    activity_code: string;
    name: string;
    action: string;
    occurred_at_utc: string;
    occurred_at_local: string;
    occurred_at_day: number;
    occurred_at_hm: string;
  }[];
}

// GET .../cleanup: post-competition time corrections (engine.CleanupSuggestions).
export interface CleanupSuggestion {
  activity_id: number;
  room: string;
  activity_code: string;
  name: string;
  is_round: boolean;
  day_number: number;
  scheduled_start_hm: string;
  scheduled_end_hm: string;
  issues: { kind: string; message: string }[];
  /** "" = review only: no suggested times, needs a human */
  confidence: "high" | "low" | "";
  /** shared by suggestions that only make sense together (a whole round
   * re-timed at once): apply / resolve / reopen them as one */
  batch?: string;
  /** when it was marked resolved: only on Cleanup.resolved entries */
  resolved_at?: string;
  resolved_at_hm?: string;
  actual_start_utc: string | null;
  actual_end_utc: string | null;
  actual_start_hm: string | null;
  actual_end_hm: string | null;
  suggested_start_utc: string | null;
  suggested_end_utc: string | null;
  suggested_start_hm: string | null;
  suggested_end_hm: string | null;
}

export interface Cleanup {
  competition_id: string;
  timezone: string;
  suggestions: CleanupSuggestion[];
  /** marked resolved: kept as recorded, never with suggested times */
  resolved: CleanupSuggestion[];
}

export interface NonSimultaneousStart {
  round_name: string;
  round_code: string;
  day_number: number;
  scheduled_start_hm: string;
  spread_min: number;
  /** earliest first */
  stages: {
    room: string;
    activity_id: number;
    name: string;
    actual_start_hm: string;
    after_first_min: number;
    note: string;
  }[];
}
