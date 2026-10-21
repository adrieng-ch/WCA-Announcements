// Package store defines the persistence seam the engine works against.
//
// The engine (advance/finish/revert/report) depends only on the Store
// interface, so it can be unit-tested with an in-memory fake and run in
// production against Postgres (internal/pg). Domain types here are plain Go
// with no driver dependency.
//
// Every table is scoped by competitionID (the WCA competition id, e.g.
// "SwissNationals2026"): WCIF room/activity ids are only unique WITHIN one
// competition's export, so almost every method takes competitionID as its
// first real argument to stay tenant-safe when several competitions are
// loaded at once.
package store

import (
	"context"
	"time"
)

// Competition is the anchor row every other table's competition_id
// references -- one per WCA competition ever loaded, never wiped.
type Competition struct {
	ID                string
	Name              string
	Timezone          string
	WCIFPath          string
	ScheduleErrorsRaw string // JSON array, see wcif.Mismatch
	AuthorizedIDsRaw  string // JSON array of WCA user ids
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// CompetitionSummary is the lightweight row for the history/active listing.
type CompetitionSummary struct {
	ID        string
	Name      string
	Timezone  string
	CreatedAt time.Time
	UpdatedAt time.Time
	RoomCount int
	// OpenCount is how many in-schedule round activities are still
	// pending/current. 0 means the competition has run to completion.
	OpenCount int
}

func (c CompetitionSummary) Active() bool { return c.OpenCount > 0 }

type Room struct {
	ID                int64
	Name              string
	Color             string
	CurrentActivityID *int64
}

type Activity struct {
	ID             int64
	RoomID         int64
	RoomName       string // filled by report/read queries that JOIN rooms; "" otherwise
	ActivityCode   string
	Name           string
	IsRound        bool
	RoundCode      *string
	GroupNumber    *int32
	RoundName      *string
	ScheduledStart time.Time
	ScheduledEnd   time.Time
	Status         string // pending | current | done
	ActualStart    *time.Time
	ActualEnd      *time.Time
	TimerStartedAt *time.Time // manual countdown (e.g. FMC 60min), started via the console
	TimerHidden    bool       // cleared, but TimerStartedAt kept so it can be resumed
}

type SyncGroup struct {
	ID             int64
	RoundCode      string
	ScheduledStart time.Time
}

// Assignment is one person's competitor/scrambler/runner role in one activity.
type Assignment struct {
	ActivityID int64
	PersonName string
	Role       string // competitor | scrambler | runner
	Station    *int32
}

type LogEntry struct {
	RoomName     string
	ActivityID   int64
	ActivityCode string
	ActivityName string
	Action       string // advance | finish | revert | adjust | timer_* | resolve
	OccurredAt   time.Time
}

// ActivityNote is an organizer's free-text note on one schedule line, e.g.
// why it ran late. UpdatedBy is the WCA id (or user id) of who last wrote it.
type ActivityNote struct {
	ActivityID int64
	Note       string
	UpdatedAt  time.Time
	UpdatedBy  string
}

// LastAction is the most recent operator action in a room.
type LastAction struct {
	Action     string
	ActivityID int64
}

// DayMark is a per-room "end of day" / "start of day" marker -- tied to a
// room but no particular activity, see migration 0005_day_marks.sql.
type DayMark struct {
	ID         int64
	RoomID     int64
	Action     string // day_end | day_start
	OccurredAt time.Time
}

// Store is the full persistence surface. WithTx runs fn against a Store bound
// to a transaction; everything else may be called directly for reads.
type Store interface {
	WithTx(ctx context.Context, fn func(Store) error) error

	// ---- competitions ----
	UpsertCompetition(ctx context.Context, c Competition) error
	GetCompetition(ctx context.Context, competitionID string) (*Competition, error)
	ListCompetitions(ctx context.Context) ([]CompetitionSummary, error)
	// ResetCompetition deletes this competition and everything scoped to it
	// (cascades), so it can be reseeded from scratch. Never touches other
	// competitions.
	ResetCompetition(ctx context.Context, competitionID string) error

	// ---- seeding / competition swap ----
	InsertRoom(ctx context.Context, competitionID string, r Room) error
	InsertActivity(ctx context.Context, competitionID string, a Activity) error
	InsertSyncGroup(ctx context.Context, competitionID string, g SyncGroup) error
	InsertSyncGroupRoom(ctx context.Context, competitionID string, syncGroupID, roomID int64) error
	InsertAssignment(ctx context.Context, competitionID string, a Assignment) error
	ClearAssignments(ctx context.Context, competitionID string) error

	// ---- reads ----
	ListRooms(ctx context.Context, competitionID string) ([]Room, error)
	GetRoom(ctx context.Context, competitionID string, id int64) (*Room, error)
	ActivityByID(ctx context.Context, competitionID string, id int64) (*Activity, error)
	CurrentActivity(ctx context.Context, competitionID string, roomID int64) (*Activity, error)
	NextPending(ctx context.Context, competitionID string, roomID int64) (*Activity, error)
	NextUp(ctx context.Context, competitionID string, roomID int64, limit int) ([]Activity, error)
	LatestDone(ctx context.Context, competitionID string, roomID int64) (*Activity, error)
	// NextOtherActivity is the next non-round logistics block (lunch,
	// checkin, ...) at or after `after` -- display-only, never a pointer
	// candidate. Nil if none.
	NextOtherActivity(ctx context.Context, competitionID string, roomID int64, after time.Time) (*Activity, error)
	// NextBreak is the next venue-wide break (lunch, dinner) at or after
	// `after` in ANY room: scheduled in one room, every stage stops for it.
	NextBreak(ctx context.Context, competitionID string, after time.Time) (*Activity, error)
	// OverlappingOtherActivities are non-round logistics blocks running in
	// PARALLEL with [start, end) -- a different event's prep happening
	// alongside the current round, not a "next" gap.
	OverlappingOtherActivities(ctx context.Context, competitionID string, roomID int64, start, end time.Time) ([]Activity, error)
	Counts(ctx context.Context, competitionID string, roomID int64) (done, pending int, err error)
	GroupActivityIDs(ctx context.Context, competitionID string, roomID int64, roundCode string) ([]int64, error)
	SyncGroupID(ctx context.Context, competitionID string, roomID int64, roundCode string) (int64, bool, error)
	OtherRoomsInSyncGroup(ctx context.Context, competitionID string, syncGroupID, excludeRoomID int64) ([]Room, error)
	LastAnnouncement(ctx context.Context, competitionID string, roomID int64) (*LastAction, error) // last advance/finish/revert only
	AllActivities(ctx context.Context, competitionID string) ([]Activity, error)                   // ordered by room name, scheduled_start
	OperatorLog(ctx context.Context, competitionID string) ([]LogEntry, error)
	AssignmentsForActivity(ctx context.Context, competitionID string, activityID int64) ([]Assignment, error)
	DayMarksForRoom(ctx context.Context, competitionID string, roomID int64) ([]DayMark, error) // ordered by occurred_at
	AllDayMarks(ctx context.Context, competitionID string) ([]DayMark, error)                   // every room, for the report
	ActivityNotes(ctx context.Context, competitionID string) (map[int64]ActivityNote, error)

	// ---- writes ----
	SetRoomPointer(ctx context.Context, competitionID string, roomID int64, activityID *int64) error
	MarkDone(ctx context.Context, competitionID string, activityID int64, end time.Time) error
	MarkCurrent(ctx context.Context, competitionID string, activityID int64, start time.Time) error
	RestoreCurrent(ctx context.Context, competitionID string, activityID int64) error // status=current, actual_end=NULL
	MarkPending(ctx context.Context, competitionID string, activityID int64) error    // status=pending, actual_start/end + timer cleared
	AddAnnouncement(ctx context.Context, competitionID string, roomID, activityID int64, action string, at time.Time) error
	SetActualTimes(ctx context.Context, competitionID string, activityID int64, start, end *time.Time) error
	SetTimerStart(ctx context.Context, competitionID string, activityID int64, at *time.Time) error // also unhides it
	SetTimerHidden(ctx context.Context, competitionID string, activityID int64, hidden bool) error
	AddDayMark(ctx context.Context, competitionID string, roomID int64, action string, at time.Time) error
	// SetDayMarkTime addresses the mark by its own globally-unique id, so no
	// competitionID is needed here.
	SetDayMarkTime(ctx context.Context, id int64, at time.Time) error
	DeleteDayMark(ctx context.Context, id int64) error
	// SetActivityNote writes (or, with an empty note, deletes) a line's note.
	SetActivityNote(ctx context.Context, competitionID string, n ActivityNote) error

	// ---- reconcile (mid-competition schedule edits) ----
	UpdateActivitySchedule(ctx context.Context, competitionID string, a Activity) error // schedule fields only; keeps status/actuals; in_schedule -> true
	SetInSchedule(ctx context.Context, competitionID string, activityID int64, v bool) error
	DeleteActivity(ctx context.Context, competitionID string, activityID int64) error
	ClearSyncGroups(ctx context.Context, competitionID string) error      // wipes sync_groups + sync_group_rooms
	RederiveRoomPointers(ctx context.Context, competitionID string) error // rooms.current_activity_id <- the room's status='current' activity
}
