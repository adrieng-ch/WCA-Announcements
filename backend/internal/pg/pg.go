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
// CREATE TABLE IF NOT EXISTS so re-running is safe.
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

func toRoom(r db.Room) store.Room {
	return store.Room{ID: r.ID, Name: r.Name, Color: str(r.Color), CurrentActivityID: r.CurrentActivityID}
}

func toActivity(a db.Activity, roomName string) store.Activity {
	return store.Activity{
		ID: a.ID, RoomID: a.RoomID, RoomName: roomName, ActivityCode: a.ActivityCode, Name: a.Name,
		IsRound: a.IsRound, RoundCode: a.RoundCode, GroupNumber: a.GroupNumber, RoundName: a.RoundName,
		ScheduledStart: a.ScheduledStart, ScheduledEnd: a.ScheduledEnd, Status: a.Status,
		ActualStart: a.ActualStart, ActualEnd: a.ActualEnd, TimerStartedAt: a.TimerStartedAt,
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

// ---- seeding ----

func (s *Store) Reset(ctx context.Context) error { return s.q.Reset(ctx) }

func (s *Store) InsertRoom(ctx context.Context, r store.Room) error {
	var color *string
	if r.Color != "" {
		color = &r.Color
	}
	return s.q.InsertRoom(ctx, db.InsertRoomParams{ID: r.ID, Name: r.Name, Color: color})
}

func (s *Store) InsertActivity(ctx context.Context, a store.Activity) error {
	return s.q.InsertActivity(ctx, db.InsertActivityParams{
		ID: a.ID, RoomID: a.RoomID, ActivityCode: a.ActivityCode, Name: a.Name, IsRound: a.IsRound,
		RoundCode: a.RoundCode, GroupNumber: a.GroupNumber, RoundName: a.RoundName,
		ScheduledStart: a.ScheduledStart, ScheduledEnd: a.ScheduledEnd,
	})
}

func (s *Store) InsertSyncGroup(ctx context.Context, g store.SyncGroup) error {
	return s.q.InsertSyncGroup(ctx, db.InsertSyncGroupParams{
		ID: g.ID, RoundCode: g.RoundCode, ScheduledStart: g.ScheduledStart,
	})
}

func (s *Store) InsertSyncGroupRoom(ctx context.Context, sgID, roomID int64) error {
	return s.q.InsertSyncGroupRoom(ctx, db.InsertSyncGroupRoomParams{SyncGroupID: sgID, RoomID: roomID})
}

func (s *Store) SetMeta(ctx context.Context, k, v string) error {
	return s.q.SetMeta(ctx, db.SetMetaParams{Key: k, Value: v})
}

// ---- reads ----

func (s *Store) Meta(ctx context.Context) (map[string]string, error) {
	rows, err := s.q.ListMeta(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, m := range rows {
		out[m.Key] = m.Value
	}
	return out, nil
}

func (s *Store) ListRooms(ctx context.Context) ([]store.Room, error) {
	rows, err := s.q.ListRooms(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]store.Room, 0, len(rows))
	for _, r := range rows {
		out = append(out, toRoom(r))
	}
	return out, nil
}

func (s *Store) GetRoom(ctx context.Context, id int64) (*store.Room, error) {
	r, err := s.q.GetRoom(ctx, id)
	p, err := nilIfNoRows(r, err)
	if p == nil || err != nil {
		return nil, err
	}
	v := toRoom(*p)
	return &v, nil
}

func (s *Store) ActivityByID(ctx context.Context, id int64) (*store.Activity, error) {
	a, err := s.q.GetActivity(ctx, id)
	p, err := nilIfNoRows(a, err)
	if p == nil || err != nil {
		return nil, err
	}
	v := toActivity(*p, "")
	return &v, nil
}

func (s *Store) CurrentActivity(ctx context.Context, roomID int64) (*store.Activity, error) {
	a, err := s.q.CurrentActivity(ctx, roomID)
	p, err := nilIfNoRows(a, err)
	if p == nil || err != nil {
		return nil, err
	}
	v := toActivity(*p, "")
	return &v, nil
}

func (s *Store) NextPending(ctx context.Context, roomID int64) (*store.Activity, error) {
	a, err := s.q.NextPending(ctx, roomID)
	p, err := nilIfNoRows(a, err)
	if p == nil || err != nil {
		return nil, err
	}
	v := toActivity(*p, "")
	return &v, nil
}

func (s *Store) NextUp(ctx context.Context, roomID int64, limit int) ([]store.Activity, error) {
	rows, err := s.q.NextUp(ctx, db.NextUpParams{RoomID: roomID, Limit: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]store.Activity, 0, len(rows))
	for _, a := range rows {
		out = append(out, toActivity(a, ""))
	}
	return out, nil
}

func (s *Store) LatestDone(ctx context.Context, roomID int64) (*store.Activity, error) {
	a, err := s.q.LatestDone(ctx, roomID)
	p, err := nilIfNoRows(a, err)
	if p == nil || err != nil {
		return nil, err
	}
	v := toActivity(*p, "")
	return &v, nil
}

func (s *Store) Counts(ctx context.Context, roomID int64) (int, int, error) {
	r, err := s.q.Counts(ctx, roomID)
	return int(r.Done), int(r.Pending), err
}

func (s *Store) NextOtherActivity(ctx context.Context, roomID int64, after time.Time) (*store.Activity, error) {
	a, err := s.q.NextOtherActivity(ctx, db.NextOtherActivityParams{RoomID: roomID, ScheduledStart: after})
	p, err := nilIfNoRows(a, err)
	if p == nil || err != nil {
		return nil, err
	}
	v := toActivity(*p, "")
	return &v, nil
}

func (s *Store) OverlappingOtherActivities(ctx context.Context, roomID int64, start, end time.Time) ([]store.Activity, error) {
	rows, err := s.q.OverlappingOtherActivities(ctx, db.OverlappingOtherActivitiesParams{
		RoomID: roomID, ScheduledStart: start, ScheduledEnd: end,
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

func (s *Store) GroupActivityIDs(ctx context.Context, roomID int64, roundCode string) ([]int64, error) {
	rc := roundCode
	return s.q.GroupActivityIDs(ctx, db.GroupActivityIDsParams{RoomID: roomID, RoundCode: &rc})
}

func (s *Store) SyncGroupID(ctx context.Context, roomID int64, roundCode string) (int64, bool, error) {
	id, err := s.q.SyncGroupID(ctx, db.SyncGroupIDParams{RoundCode: roundCode, RoomID: roomID})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

func (s *Store) OtherRoomsInSyncGroup(ctx context.Context, sgID, exclude int64) ([]store.Room, error) {
	rows, err := s.q.OtherRoomsInSyncGroup(ctx, db.OtherRoomsInSyncGroupParams{SyncGroupID: sgID, RoomID: exclude})
	if err != nil {
		return nil, err
	}
	out := make([]store.Room, 0, len(rows))
	for _, r := range rows {
		out = append(out, toRoom(r))
	}
	return out, nil
}

func (s *Store) LastAnnouncement(ctx context.Context, roomID int64) (*store.LastAction, error) {
	r, err := s.q.LastAnnouncement(ctx, roomID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &store.LastAction{Action: r.Action, ActivityID: r.ActivityID}, nil
}

func (s *Store) AllActivities(ctx context.Context) ([]store.Activity, error) {
	rows, err := s.q.AllActivities(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]store.Activity, 0, len(rows))
	for _, row := range rows {
		out = append(out, toActivity(row.Activity, row.RoomName))
	}
	return out, nil
}

func (s *Store) OperatorLog(ctx context.Context) ([]store.LogEntry, error) {
	rows, err := s.q.OperatorLog(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]store.LogEntry, 0, len(rows))
	for _, r := range rows {
		out = append(out, store.LogEntry{
			RoomName: r.Room, ActivityCode: r.ActivityCode, ActivityName: r.Name,
			Action: r.Action, OccurredAt: r.OccurredAt,
		})
	}
	return out, nil
}

// ---- writes ----

func (s *Store) SetRoomPointer(ctx context.Context, roomID int64, activityID *int64) error {
	return s.q.SetRoomPointer(ctx, db.SetRoomPointerParams{ID: roomID, CurrentActivityID: activityID})
}

func (s *Store) MarkDone(ctx context.Context, id int64, end time.Time) error {
	return s.q.MarkDone(ctx, db.MarkDoneParams{ID: id, ActualEnd: &end})
}

func (s *Store) MarkCurrent(ctx context.Context, id int64, start time.Time) error {
	return s.q.MarkCurrent(ctx, db.MarkCurrentParams{ID: id, ActualStart: &start})
}

func (s *Store) RestoreCurrent(ctx context.Context, id int64) error {
	return s.q.RestoreCurrent(ctx, id)
}

func (s *Store) MarkPending(ctx context.Context, id int64) error { return s.q.MarkPending(ctx, id) }

func (s *Store) AddAnnouncement(ctx context.Context, roomID, activityID int64, action string, at time.Time) error {
	return s.q.AddAnnouncement(ctx, db.AddAnnouncementParams{
		RoomID: roomID, ActivityID: activityID, Action: action, OccurredAt: at,
	})
}

func (s *Store) SetActualTimes(ctx context.Context, id int64, start, end *time.Time) error {
	return s.q.SetActualTimes(ctx, db.SetActualTimesParams{ID: id, ActualStart: start, ActualEnd: end})
}

func (s *Store) SetTimerStart(ctx context.Context, id int64, at *time.Time) error {
	return s.q.SetTimerStart(ctx, db.SetTimerStartParams{ID: id, TimerStartedAt: at})
}

func (s *Store) UpdateActivitySchedule(ctx context.Context, a store.Activity) error {
	return s.q.UpdateActivitySchedule(ctx, db.UpdateActivityScheduleParams{
		ID: a.ID, RoomID: a.RoomID, ActivityCode: a.ActivityCode, Name: a.Name, IsRound: a.IsRound,
		RoundCode: a.RoundCode, GroupNumber: a.GroupNumber, RoundName: a.RoundName,
		ScheduledStart: a.ScheduledStart, ScheduledEnd: a.ScheduledEnd,
	})
}

func (s *Store) SetInSchedule(ctx context.Context, id int64, v bool) error {
	return s.q.SetInSchedule(ctx, id, v)
}

func (s *Store) DeleteActivity(ctx context.Context, id int64) error {
	return s.q.DeleteActivity(ctx, id)
}

func (s *Store) ClearSyncGroups(ctx context.Context) error {
	if err := s.q.ClearSyncGroups(ctx); err != nil { // sync_group_rooms first (FK)
		return err
	}
	return s.q.ClearSyncGroupsHead(ctx)
}

func (s *Store) RederiveRoomPointers(ctx context.Context) error {
	return s.q.RederiveRoomPointers(ctx)
}

func (s *Store) InsertAssignment(ctx context.Context, a store.Assignment) error {
	return s.q.InsertAssignment(ctx, db.InsertAssignmentParams{
		ActivityID: a.ActivityID, PersonName: a.PersonName, Role: a.Role, Station: a.Station,
	})
}

func (s *Store) ClearAssignments(ctx context.Context) error { return s.q.ClearAssignments(ctx) }

func (s *Store) AssignmentsForActivity(ctx context.Context, activityID int64) ([]store.Assignment, error) {
	rows, err := s.q.AssignmentsForActivity(ctx, activityID)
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

func (s *Store) AddDayMark(ctx context.Context, roomID int64, action string, at time.Time) error {
	return s.q.AddDayMark(ctx, db.AddDayMarkParams{RoomID: roomID, Action: action, OccurredAt: at})
}

func (s *Store) SetDayMarkTime(ctx context.Context, id int64, at time.Time) error {
	return s.q.SetDayMarkTime(ctx, db.SetDayMarkTimeParams{ID: id, OccurredAt: at})
}

func (s *Store) DayMarksForRoom(ctx context.Context, roomID int64) ([]store.DayMark, error) {
	rows, err := s.q.DayMarksForRoom(ctx, roomID)
	if err != nil {
		return nil, err
	}
	out := make([]store.DayMark, 0, len(rows))
	for _, r := range rows {
		out = append(out, store.DayMark{ID: r.ID, RoomID: r.RoomID, Action: r.Action, OccurredAt: r.OccurredAt})
	}
	return out, nil
}

func (s *Store) AllDayMarks(ctx context.Context) ([]store.DayMark, error) {
	rows, err := s.q.AllDayMarks(ctx)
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
