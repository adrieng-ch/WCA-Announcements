// Package pg adapts the sqlc-generated queries (internal/pg/db) to the
// store.Store interface the engine depends on. It owns the pgxpool and the
// transaction boundary.
package pg

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wcaannounce/internal/pg/db"
	"wcaannounce/internal/store"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

type Store struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

// New opens a pool and returns a Store. Caller owns Close.
func New(ctx context.Context, dsn string) (*Store, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool, q: db.New(pool)}, nil
}

func (s *Store) Close() { s.pool.Close() }

// Migrate applies every embedded migration in order. Migrations use
// CREATE TABLE IF NOT EXISTS / ADD COLUMN IF NOT EXISTS so re-running is safe.
func (s *Store) Migrate(ctx context.Context) error {
	names, err := fs.Glob(migrationsFS, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, name := range names {
		ddl, err := migrationsFS.ReadFile(name)
		if err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx, string(ddl)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) WithTx(ctx context.Context, fn func(store.Store) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	txStore := &Store{pool: s.pool, q: s.q.WithTx(tx)}
	if err := fn(txStore); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ---- conversions ----

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func strp(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func toRoom(id int64, name string, color *string, cur *int64) store.Room {
	return store.Room{ID: id, Name: name, Color: str(color), CurrentActivityID: cur}
}

func toActivity(a db.Activity, roomName string) store.Activity {
	return store.Activity{
		ID: a.ID, RoomID: a.RoomID, RoomName: roomName, ActivityCode: a.ActivityCode, Name: a.Name,
		IsRound: a.IsRound, RoundCode: a.RoundCode, GroupNumber: a.GroupNumber, RoundName: a.RoundName,
		ScheduledStart: a.ScheduledStart, ScheduledEnd: a.ScheduledEnd, Status: a.Status,
		ActualStart: a.ActualStart, ActualEnd: a.ActualEnd, TimerStartedAt: a.TimerStartedAt, TimerHidden: a.TimerHidden,
	}
}

func toCompetition(c db.Competition) store.Competition {
	return store.Competition{
		ID: c.ID, Name: c.Name, Timezone: c.Timezone, WCIFPath: str(c.WcifPath),
		ScheduleErrorsRaw: c.ScheduleErrors, AuthorizedIDsRaw: c.AuthorizedUserIds,
		CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
}

func nilIfNoRows[T any](v T, err error) (*T, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// ---- competitions ----

func (s *Store) UpsertCompetition(ctx context.Context, c store.Competition) error {
	return s.q.UpsertCompetition(ctx, db.UpsertCompetitionParams{
		ID: c.ID, Name: c.Name, Timezone: c.Timezone, WcifPath: strp(c.WCIFPath),
		ScheduleErrors: c.ScheduleErrorsRaw, AuthorizedUserIds: c.AuthorizedIDsRaw,
	})
}

func (s *Store) GetCompetition(ctx context.Context, id string) (*store.Competition, error) {
	c, err := s.q.GetCompetition(ctx, id)
	p, err := nilIfNoRows(c, err)
	if p == nil || err != nil {
		return nil, err
	}
	v := toCompetition(*p)
	return &v, nil
}

func (s *Store) ListCompetitions(ctx context.Context) ([]store.CompetitionSummary, error) {
	rows, err := s.q.ListCompetitions(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]store.CompetitionSummary, 0, len(rows))
	for _, r := range rows {
		out = append(out, store.CompetitionSummary{
			ID: r.ID, Name: r.Name, Timezone: r.Timezone, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
			RoomCount: int(r.RoomCount), OpenCount: int(r.OpenCount),
		})
	}
	return out, nil
}

func (s *Store) ResetCompetition(ctx context.Context, id string) error {
	return s.q.ResetCompetition(ctx, id)
}

// ---- seeding ----

func (s *Store) InsertRoom(ctx context.Context, compID string, r store.Room) error {
	var color *string
	if r.Color != "" {
		color = &r.Color
	}
	return s.q.InsertRoom(ctx, db.InsertRoomParams{CompetitionID: compID, ID: r.ID, Name: r.Name, Color: color})
}

func (s *Store) InsertActivity(ctx context.Context, compID string, a store.Activity) error {
	return s.q.InsertActivity(ctx, db.InsertActivityParams{
		CompetitionID: compID, ID: a.ID, RoomID: a.RoomID, ActivityCode: a.ActivityCode, Name: a.Name, IsRound: a.IsRound,
		RoundCode: a.RoundCode, GroupNumber: a.GroupNumber, RoundName: a.RoundName,
		ScheduledStart: a.ScheduledStart, ScheduledEnd: a.ScheduledEnd,
	})
}

func (s *Store) InsertSyncGroup(ctx context.Context, compID string, g store.SyncGroup) error {
	return s.q.InsertSyncGroup(ctx, db.InsertSyncGroupParams{
		CompetitionID: compID, ID: g.ID, RoundCode: g.RoundCode, ScheduledStart: g.ScheduledStart,
	})
}

func (s *Store) InsertSyncGroupRoom(ctx context.Context, compID string, sgID, roomID int64) error {
	return s.q.InsertSyncGroupRoom(ctx, db.InsertSyncGroupRoomParams{CompetitionID: compID, SyncGroupID: sgID, RoomID: roomID})
}

// ---- reads ----

func (s *Store) ListRooms(ctx context.Context, compID string) ([]store.Room, error) {
	rows, err := s.q.ListRooms(ctx, compID)
	if err != nil {
		return nil, err
	}
	out := make([]store.Room, 0, len(rows))
	for _, r := range rows {
		out = append(out, toRoom(r.ID, r.Name, r.Color, r.CurrentActivityID))
	}
	return out, nil
}

func (s *Store) GetRoom(ctx context.Context, compID string, id int64) (*store.Room, error) {
	r, err := s.q.GetRoom(ctx, db.GetRoomParams{CompetitionID: compID, ID: id})
	p, err := nilIfNoRows(r, err)
	if p == nil || err != nil {
		return nil, err
	}
	v := toRoom(p.ID, p.Name, p.Color, p.CurrentActivityID)
	return &v, nil
}

func (s *Store) ActivityByID(ctx context.Context, compID string, id int64) (*store.Activity, error) {
	a, err := s.q.GetActivity(ctx, db.GetActivityParams{CompetitionID: compID, ID: id})
	p, err := nilIfNoRows(a, err)
	if p == nil || err != nil {
		return nil, err
	}
	v := toActivity(*p, "")
	return &v, nil
}

func (s *Store) CurrentActivity(ctx context.Context, compID string, roomID int64) (*store.Activity, error) {
	a, err := s.q.CurrentActivity(ctx, db.CurrentActivityParams{CompetitionID: compID, RoomID: roomID})
	p, err := nilIfNoRows(a, err)
	if p == nil || err != nil {
		return nil, err
	}
	v := toActivity(*p, "")
	return &v, nil
}

func (s *Store) NextPending(ctx context.Context, compID string, roomID int64) (*store.Activity, error) {
	a, err := s.q.NextPending(ctx, db.NextPendingParams{CompetitionID: compID, RoomID: roomID})
	p, err := nilIfNoRows(a, err)
	if p == nil || err != nil {
		return nil, err
	}
	v := toActivity(*p, "")
	return &v, nil
}

func (s *Store) NextUp(ctx context.Context, compID string, roomID int64, limit int) ([]store.Activity, error) {
	rows, err := s.q.NextUp(ctx, db.NextUpParams{CompetitionID: compID, RoomID: roomID, Limit: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]store.Activity, 0, len(rows))
	for _, a := range rows {
		out = append(out, toActivity(a, ""))
	}
	return out, nil
}

func (s *Store) LatestDone(ctx context.Context, compID string, roomID int64) (*store.Activity, error) {
	a, err := s.q.LatestDone(ctx, db.LatestDoneParams{CompetitionID: compID, RoomID: roomID})
	p, err := nilIfNoRows(a, err)
	if p == nil || err != nil {
		return nil, err
	}
	v := toActivity(*p, "")
	return &v, nil
}

func (s *Store) Counts(ctx context.Context, compID string, roomID int64) (int, int, error) {
	r, err := s.q.Counts(ctx, db.CountsParams{CompetitionID: compID, RoomID: roomID})
	return int(r.Done), int(r.Pending), err
}

func (s *Store) NextOtherActivity(ctx context.Context, compID string, roomID int64, after time.Time) (*store.Activity, error) {
	a, err := s.q.NextOtherActivity(ctx, db.NextOtherActivityParams{CompetitionID: compID, RoomID: roomID, ScheduledStart: after})
	p, err := nilIfNoRows(a, err)
	if p == nil || err != nil {
		return nil, err
	}
	v := toActivity(*p, "")
	return &v, nil
}

func (s *Store) NextBreak(ctx context.Context, compID string, after time.Time) (*store.Activity, error) {
	a, err := s.q.NextBreak(ctx, db.NextBreakParams{CompetitionID: compID, ScheduledStart: after})
	p, err := nilIfNoRows(a, err)
	if p == nil || err != nil {
		return nil, err
	}
	v := toActivity(*p, "")
	return &v, nil
}

func (s *Store) OverlappingOtherActivities(ctx context.Context, compID string, roomID int64, start, end time.Time) ([]store.Activity, error) {
	rows, err := s.q.OverlappingOtherActivities(ctx, db.OverlappingOtherActivitiesParams{
		CompetitionID: compID, RoomID: roomID, ScheduledStart: start, ScheduledEnd: end,
	})
	if err != nil {
		return nil, err
	}
	out := make([]store.Activity, 0, len(rows))
	for _, a := range rows {
		out = append(out, toActivity(a, ""))
	}
	return out, nil
}

func (s *Store) GroupActivityIDs(ctx context.Context, compID string, roomID int64, roundCode string) ([]int64, error) {
	rc := roundCode
	return s.q.GroupActivityIDs(ctx, db.GroupActivityIDsParams{CompetitionID: compID, RoomID: roomID, RoundCode: &rc})
}

func (s *Store) SyncGroupID(ctx context.Context, compID string, roomID int64, roundCode string) (int64, bool, error) {
	id, err := s.q.SyncGroupID(ctx, db.SyncGroupIDParams{CompetitionID: compID, RoundCode: roundCode, RoomID: roomID})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

func (s *Store) OtherRoomsInSyncGroup(ctx context.Context, compID string, sgID, exclude int64) ([]store.Room, error) {
	rows, err := s.q.OtherRoomsInSyncGroup(ctx, db.OtherRoomsInSyncGroupParams{CompetitionID: compID, SyncGroupID: sgID, RoomID: exclude})
	if err != nil {
		return nil, err
	}
	out := make([]store.Room, 0, len(rows))
	for _, r := range rows {
		out = append(out, toRoom(r.ID, r.Name, r.Color, r.CurrentActivityID))
	}
	return out, nil
}

func (s *Store) LastAnnouncement(ctx context.Context, compID string, roomID int64) (*store.LastAction, error) {
	r, err := s.q.LastAnnouncement(ctx, db.LastAnnouncementParams{CompetitionID: compID, RoomID: roomID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &store.LastAction{Action: r.Action, ActivityID: r.ActivityID}, nil
}

func (s *Store) AllActivities(ctx context.Context, compID string) ([]store.Activity, error) {
	rows, err := s.q.AllActivities(ctx, compID)
	if err != nil {
		return nil, err
	}
	out := make([]store.Activity, 0, len(rows))
	for _, row := range rows {
		out = append(out, toActivity(row.Activity, row.RoomName))
	}
	return out, nil
}

func (s *Store) OperatorLog(ctx context.Context, compID string) ([]store.LogEntry, error) {
	rows, err := s.q.OperatorLog(ctx, compID)
	if err != nil {
		return nil, err
	}
	out := make([]store.LogEntry, 0, len(rows))
	for _, r := range rows {
		out = append(out, store.LogEntry{
			RoomName: r.Room, ActivityID: r.ActivityID, ActivityCode: r.ActivityCode, ActivityName: r.Name,
			Action: r.Action, OccurredAt: r.OccurredAt,
		})
	}
	return out, nil
}

func (s *Store) ActivityNotes(ctx context.Context, compID string) (map[int64]store.ActivityNote, error) {
	rows, err := s.q.ActivityNotes(ctx, compID)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]store.ActivityNote, len(rows))
	for _, r := range rows {
		out[r.ActivityID] = store.ActivityNote{ActivityID: r.ActivityID, Note: r.Note, UpdatedAt: r.UpdatedAt, UpdatedBy: r.UpdatedBy}
	}
	return out, nil
}

// ---- writes ----

func (s *Store) SetActivityNote(ctx context.Context, compID string, n store.ActivityNote) error {
	if n.Note == "" {
		return s.q.DeleteActivityNote(ctx, db.DeleteActivityNoteParams{CompetitionID: compID, ActivityID: n.ActivityID})
	}
	return s.q.UpsertActivityNote(ctx, db.UpsertActivityNoteParams{
		CompetitionID: compID, ActivityID: n.ActivityID, Note: n.Note, UpdatedAt: n.UpdatedAt, UpdatedBy: n.UpdatedBy,
	})
}

func (s *Store) SetRoomPointer(ctx context.Context, compID string, roomID int64, activityID *int64) error {
	return s.q.SetRoomPointer(ctx, db.SetRoomPointerParams{CompetitionID: compID, ID: roomID, CurrentActivityID: activityID})
}

func (s *Store) MarkDone(ctx context.Context, compID string, id int64, end time.Time) error {
	return s.q.MarkDone(ctx, db.MarkDoneParams{CompetitionID: compID, ID: id, ActualEnd: &end})
}

func (s *Store) MarkCurrent(ctx context.Context, compID string, id int64, start time.Time) error {
	return s.q.MarkCurrent(ctx, db.MarkCurrentParams{CompetitionID: compID, ID: id, ActualStart: &start})
}

func (s *Store) RestoreCurrent(ctx context.Context, compID string, id int64) error {
	return s.q.RestoreCurrent(ctx, db.RestoreCurrentParams{CompetitionID: compID, ID: id})
}

func (s *Store) MarkPending(ctx context.Context, compID string, id int64) error {
	return s.q.MarkPending(ctx, db.MarkPendingParams{CompetitionID: compID, ID: id})
}

func (s *Store) AddAnnouncement(ctx context.Context, compID string, roomID, activityID int64, action string, at time.Time) error {
	return s.q.AddAnnouncement(ctx, db.AddAnnouncementParams{
		CompetitionID: compID, RoomID: roomID, ActivityID: activityID, Action: action, OccurredAt: at,
	})
}

func (s *Store) SetActualTimes(ctx context.Context, compID string, id int64, start, end *time.Time) error {
	return s.q.SetActualTimes(ctx, db.SetActualTimesParams{CompetitionID: compID, ID: id, ActualStart: start, ActualEnd: end})
}

func (s *Store) SetTimerStart(ctx context.Context, compID string, id int64, at *time.Time) error {
	return s.q.SetTimerStart(ctx, db.SetTimerStartParams{CompetitionID: compID, ID: id, TimerStartedAt: at})
}

func (s *Store) SetTimerHidden(ctx context.Context, compID string, id int64, hidden bool) error {
	return s.q.SetTimerHidden(ctx, db.SetTimerHiddenParams{CompetitionID: compID, ID: id, TimerHidden: hidden})
}

func (s *Store) UpdateActivitySchedule(ctx context.Context, compID string, a store.Activity) error {
	return s.q.UpdateActivitySchedule(ctx, db.UpdateActivityScheduleParams{
		CompetitionID: compID, ID: a.ID, RoomID: a.RoomID, ActivityCode: a.ActivityCode, Name: a.Name, IsRound: a.IsRound,
		RoundCode: a.RoundCode, GroupNumber: a.GroupNumber, RoundName: a.RoundName,
		ScheduledStart: a.ScheduledStart, ScheduledEnd: a.ScheduledEnd,
	})
}

func (s *Store) SetInSchedule(ctx context.Context, compID string, id int64, v bool) error {
	return s.q.SetInSchedule(ctx, db.SetInScheduleParams{CompetitionID: compID, ID: id, InSchedule: v})
}

func (s *Store) DeleteActivity(ctx context.Context, compID string, id int64) error {
	return s.q.DeleteActivity(ctx, db.DeleteActivityParams{CompetitionID: compID, ID: id})
}

func (s *Store) ClearSyncGroups(ctx context.Context, compID string) error {
	if err := s.q.ClearSyncGroups(ctx, compID); err != nil { // sync_group_rooms first (FK)
		return err
	}
	return s.q.ClearSyncGroupsHead(ctx, compID)
}

func (s *Store) RederiveRoomPointers(ctx context.Context, compID string) error {
	return s.q.RederiveRoomPointers(ctx, compID)
}

func (s *Store) InsertAssignment(ctx context.Context, compID string, a store.Assignment) error {
	return s.q.InsertAssignment(ctx, db.InsertAssignmentParams{
		CompetitionID: compID, ActivityID: a.ActivityID, PersonName: a.PersonName, Role: a.Role, Station: a.Station,
	})
}

func (s *Store) ClearAssignments(ctx context.Context, compID string) error {
	return s.q.ClearAssignments(ctx, compID)
}

func (s *Store) AssignmentsForActivity(ctx context.Context, compID string, activityID int64) ([]store.Assignment, error) {
	rows, err := s.q.AssignmentsForActivity(ctx, db.AssignmentsForActivityParams{CompetitionID: compID, ActivityID: activityID})
	if err != nil {
		return nil, err
	}
	out := make([]store.Assignment, 0, len(rows))
	for _, r := range rows {
		out = append(out, store.Assignment{
			ActivityID: activityID, PersonName: r.PersonName, Role: r.Role, Station: r.Station,
		})
	}
	return out, nil
}

func (s *Store) AddDayMark(ctx context.Context, compID string, roomID int64, action string, at time.Time) error {
	return s.q.AddDayMark(ctx, db.AddDayMarkParams{CompetitionID: compID, RoomID: roomID, Action: action, OccurredAt: at})
}

func (s *Store) SetDayMarkTime(ctx context.Context, id int64, at time.Time) error {
	return s.q.SetDayMarkTime(ctx, db.SetDayMarkTimeParams{ID: id, OccurredAt: at})
}

func (s *Store) DeleteDayMark(ctx context.Context, id int64) error {
	return s.q.DeleteDayMark(ctx, id)
}

func (s *Store) DayMarksForRoom(ctx context.Context, compID string, roomID int64) ([]store.DayMark, error) {
	rows, err := s.q.DayMarksForRoom(ctx, db.DayMarksForRoomParams{CompetitionID: compID, RoomID: roomID})
	if err != nil {
		return nil, err
	}
	out := make([]store.DayMark, 0, len(rows))
	for _, r := range rows {
		out = append(out, store.DayMark{ID: r.ID, RoomID: r.RoomID, Action: r.Action, OccurredAt: r.OccurredAt})
	}
	return out, nil
}

func (s *Store) AllDayMarks(ctx context.Context, compID string) ([]store.DayMark, error) {
	rows, err := s.q.AllDayMarks(ctx, compID)
	if err != nil {
		return nil, err
	}
	out := make([]store.DayMark, 0, len(rows))
	for _, r := range rows {
		out = append(out, store.DayMark{ID: r.ID, RoomID: r.RoomID, Action: r.Action, OccurredAt: r.OccurredAt})
	}
	return out, nil
}

var _ store.Store = (*Store)(nil)
