package engine

import (
	"context"
	"sort"
	"time"

	"wcaannounce/internal/store"
)

// fakeStore is an in-memory store.Store for engine tests. WithTx is a no-op
// wrapper (tests are single-goroutine); everything else mutates maps
// directly. Every entity is keyed by (competitionID, id) -- just like the
// real Postgres schema -- so tests can prove two competitions with
// colliding WCIF ids stay isolated.
type fakeStore struct {
	competitions map[string]*store.Competition
	rooms        map[key]*store.Room
	acts         map[key]*store.Activity
	inSched      map[key]bool // (comp,activity id) -> in_schedule (default true when absent)
	syncG        map[key]store.SyncGroup
	syncGRoom    map[key][]int64 // (comp,sgID) -> roomIDs
	asgs         []asg
	annFull      []ann
	dayMarks     []markEntry
	notes        map[key]store.ActivityNote
}

type key struct {
	comp string
	id   int64
}

type asg struct {
	comp string
	store.Assignment
}

type ann struct {
	comp               string
	roomID, activityID int64
	action             string
	at                 time.Time
	code, name         string // the activity's, as logged
}

type markEntry struct {
	comp string
	store.DayMark
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		competitions: map[string]*store.Competition{},
		rooms:        map[key]*store.Room{}, acts: map[key]*store.Activity{},
		inSched: map[key]bool{},
		syncG:   map[key]store.SyncGroup{}, syncGRoom: map[key][]int64{},
		notes: map[key]store.ActivityNote{},
	}
}

func (f *fakeStore) inScheduleOf(comp string, id int64) bool {
	v, ok := f.inSched[key{comp, id}]
	return !ok || v
}

func (f *fakeStore) WithTx(ctx context.Context, fn func(store.Store) error) error { return fn(f) }

// ---- competitions ----

func (f *fakeStore) UpsertCompetition(ctx context.Context, c store.Competition) error {
	cc := c
	if existing, ok := f.competitions[c.ID]; ok {
		cc.CreatedAt = existing.CreatedAt
	} else {
		cc.CreatedAt = time.Now()
	}
	cc.UpdatedAt = time.Now()
	f.competitions[c.ID] = &cc
	return nil
}

func (f *fakeStore) GetCompetition(ctx context.Context, compID string) (*store.Competition, error) {
	c, ok := f.competitions[compID]
	if !ok {
		return nil, nil
	}
	cc := *c
	return &cc, nil
}

func (f *fakeStore) ListCompetitions(ctx context.Context) ([]store.CompetitionSummary, error) {
	var out []store.CompetitionSummary
	for id, c := range f.competitions {
		var rooms, open int
		for k := range f.rooms {
			if k.comp == id {
				rooms++
			}
		}
		for k, a := range f.acts {
			if k.comp != id || !a.IsRound || !f.inScheduleOf(id, a.ID) {
				continue
			}
			if a.Status == "pending" || a.Status == "current" {
				open++
			}
		}
		out = append(out, store.CompetitionSummary{
			ID: c.ID, Name: c.Name, Timezone: c.Timezone, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
			RoomCount: rooms, OpenCount: open,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (f *fakeStore) ResetCompetition(ctx context.Context, compID string) error {
	delete(f.competitions, compID)
	for k := range f.rooms {
		if k.comp == compID {
			delete(f.rooms, k)
		}
	}
	for k := range f.acts {
		if k.comp == compID {
			delete(f.acts, k)
			delete(f.inSched, k)
			delete(f.notes, k)
		}
	}
	for k := range f.syncG {
		if k.comp == compID {
			delete(f.syncG, k)
			delete(f.syncGRoom, k)
		}
	}
	kept := f.asgs[:0]
	for _, a := range f.asgs {
		if a.comp != compID {
			kept = append(kept, a)
		}
	}
	f.asgs = kept
	keptAnn := f.annFull[:0]
	for _, a := range f.annFull {
		if a.comp != compID {
			keptAnn = append(keptAnn, a)
		}
	}
	f.annFull = keptAnn
	keptMarks := f.dayMarks[:0]
	for _, m := range f.dayMarks {
		if m.comp != compID {
			keptMarks = append(keptMarks, m)
		}
	}
	f.dayMarks = keptMarks
	return nil
}

func (f *fakeStore) InsertRoom(ctx context.Context, compID string, r store.Room) error {
	rr := r
	f.rooms[key{compID, r.ID}] = &rr
	return nil
}

func (f *fakeStore) InsertActivity(ctx context.Context, compID string, a store.Activity) error {
	aa := a
	f.acts[key{compID, a.ID}] = &aa
	return nil
}

func (f *fakeStore) InsertSyncGroup(ctx context.Context, compID string, g store.SyncGroup) error {
	f.syncG[key{compID, g.ID}] = g
	return nil
}

func (f *fakeStore) InsertSyncGroupRoom(ctx context.Context, compID string, sgID, roomID int64) error {
	k := key{compID, sgID}
	f.syncGRoom[k] = append(f.syncGRoom[k], roomID)
	return nil
}

func (f *fakeStore) ListRooms(ctx context.Context, compID string) ([]store.Room, error) {
	var ids []int64
	for k := range f.rooms {
		if k.comp == compID {
			ids = append(ids, k.id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := make([]store.Room, 0, len(ids))
	for _, id := range ids {
		out = append(out, *f.rooms[key{compID, id}])
	}
	return out, nil
}

func (f *fakeStore) GetRoom(ctx context.Context, compID string, id int64) (*store.Room, error) {
	r, ok := f.rooms[key{compID, id}]
	if !ok {
		return nil, nil
	}
	rr := *r
	return &rr, nil
}

func (f *fakeStore) ActivityByID(ctx context.Context, compID string, id int64) (*store.Activity, error) {
	a, ok := f.acts[key{compID, id}]
	if !ok {
		return nil, nil
	}
	aa := *a
	return &aa, nil
}

func (f *fakeStore) roomActs(compID string, roomID int64) []*store.Activity {
	var out []*store.Activity
	for k, a := range f.acts {
		if k.comp == compID && a.RoomID == roomID {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ScheduledStart.Equal(out[j].ScheduledStart) {
			return out[i].ID < out[j].ID
		}
		return out[i].ScheduledStart.Before(out[j].ScheduledStart)
	})
	return out
}

func (f *fakeStore) CurrentActivity(ctx context.Context, compID string, roomID int64) (*store.Activity, error) {
	for _, a := range f.roomActs(compID, roomID) {
		if a.Status == "current" {
			aa := *a
			return &aa, nil
		}
	}
	return nil, nil
}

func (f *fakeStore) NextPending(ctx context.Context, compID string, roomID int64) (*store.Activity, error) {
	for _, a := range f.roomActs(compID, roomID) {
		if a.Status == "pending" && a.IsRound {
			aa := *a
			return &aa, nil
		}
	}
	return nil, nil
}

func (f *fakeStore) NextUp(ctx context.Context, compID string, roomID int64, limit int) ([]store.Activity, error) {
	var out []store.Activity
	for _, a := range f.roomActs(compID, roomID) {
		if a.Status == "pending" && a.IsRound {
			out = append(out, *a)
			if len(out) == limit {
				break
			}
		}
	}
	return out, nil
}

func (f *fakeStore) LatestDone(ctx context.Context, compID string, roomID int64) (*store.Activity, error) {
	acts := f.roomActs(compID, roomID)
	for i := len(acts) - 1; i >= 0; i-- {
		if acts[i].Status == "done" && acts[i].IsRound {
			aa := *acts[i]
			return &aa, nil
		}
	}
	return nil, nil
}

func (f *fakeStore) Counts(ctx context.Context, compID string, roomID int64) (int, int, error) {
	var done, pending int
	for _, a := range f.roomActs(compID, roomID) {
		if !a.IsRound {
			continue
		}
		switch {
		case a.Status == "done": // even if it left the schedule since
			done++
		case a.Status == "pending" && f.inScheduleOf(compID, a.ID):
			pending++
		}
	}
	return done, pending, nil
}

func (f *fakeStore) NextOtherActivity(ctx context.Context, compID string, roomID int64, after time.Time) (*store.Activity, error) {
	for _, a := range f.roomActs(compID, roomID) {
		if !a.IsRound && f.inScheduleOf(compID, a.ID) && !a.ScheduledStart.Before(after) {
			aa := *a
			return &aa, nil
		}
	}
	return nil, nil
}

func (f *fakeStore) NextBreak(ctx context.Context, compID string, after time.Time) (*store.Activity, error) {
	var best *store.Activity
	for k, a := range f.acts {
		if k.comp == compID && !a.IsRound && breakCodes[a.ActivityCode] && f.inScheduleOf(compID, a.ID) &&
			!a.ScheduledStart.Before(after) && (best == nil || a.ScheduledStart.Before(best.ScheduledStart)) {
			best = a
		}
	}
	if best == nil {
		return nil, nil
	}
	aa := *best
	return &aa, nil
}

func (f *fakeStore) OverlappingOtherActivities(ctx context.Context, compID string, roomID int64, start, end time.Time) ([]store.Activity, error) {
	var out []store.Activity
	for _, a := range f.roomActs(compID, roomID) {
		if !a.IsRound && f.inScheduleOf(compID, a.ID) && a.ScheduledStart.Before(end) && a.ScheduledEnd.After(start) {
			out = append(out, *a)
		}
	}
	return out, nil
}

func (f *fakeStore) GroupActivityIDs(ctx context.Context, compID string, roomID int64, roundCode string) ([]int64, error) {
	var out []int64
	for _, a := range f.roomActs(compID, roomID) {
		if a.RoundCode != nil && *a.RoundCode == roundCode && a.GroupNumber != nil {
			out = append(out, a.ID)
		}
	}
	return out, nil
}

func (f *fakeStore) SyncGroupID(ctx context.Context, compID string, roomID int64, roundCode string) (int64, bool, error) {
	for k, g := range f.syncG {
		if k.comp != compID || g.RoundCode != roundCode {
			continue
		}
		for _, rid := range f.syncGRoom[k] {
			if rid == roomID {
				return k.id, true, nil
			}
		}
	}
	return 0, false, nil
}

func (f *fakeStore) OtherRoomsInSyncGroup(ctx context.Context, compID string, sgID, exclude int64) ([]store.Room, error) {
	var out []store.Room
	for _, rid := range f.syncGRoom[key{compID, sgID}] {
		if rid == exclude {
			continue
		}
		if r, ok := f.rooms[key{compID, rid}]; ok {
			out = append(out, *r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (f *fakeStore) LastAnnouncement(ctx context.Context, compID string, roomID int64) (*store.LastAction, error) {
	for i := len(f.annFull) - 1; i >= 0; i-- {
		switch f.annFull[i].action {
		case "advance", "finish", "revert":
		default:
			continue
		}
		if f.annFull[i].comp == compID && f.annFull[i].roomID == roomID {
			return &store.LastAction{Action: f.annFull[i].action, ActivityID: f.annFull[i].activityID}, nil
		}
	}
	return nil, nil
}

func (f *fakeStore) AllActivities(ctx context.Context, compID string) ([]store.Activity, error) {
	var out []store.Activity
	for k, a := range f.acts {
		if k.comp != compID {
			continue
		}
		aa := *a
		aa.RoomName = f.rooms[key{compID, a.RoomID}].Name
		out = append(out, aa)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RoomName != out[j].RoomName {
			return out[i].RoomName < out[j].RoomName
		}
		if !out[i].ScheduledStart.Equal(out[j].ScheduledStart) {
			return out[i].ScheduledStart.Before(out[j].ScheduledStart)
		}
		return out[i].ActivityCode < out[j].ActivityCode
	})
	return out, nil
}

func (f *fakeStore) OperatorLog(ctx context.Context, compID string) ([]store.LogEntry, error) {
	var out []store.LogEntry
	for _, e := range f.annFull {
		if e.comp != compID {
			continue
		}
		code, name := e.code, e.name // Reconcile may have deleted the activity
		if a, ok := f.acts[key{compID, e.activityID}]; ok {
			code, name = a.ActivityCode, a.Name
		}
		out = append(out, store.LogEntry{
			RoomName: f.rooms[key{compID, e.roomID}].Name, ActivityID: e.activityID, ActivityCode: code,
			ActivityName: name, Action: e.action, OccurredAt: e.at,
		})
	}
	return out, nil
}

func (f *fakeStore) SetRoomPointer(ctx context.Context, compID string, roomID int64, activityID *int64) error {
	f.rooms[key{compID, roomID}].CurrentActivityID = activityID
	return nil
}

func (f *fakeStore) MarkDone(ctx context.Context, compID string, id int64, end time.Time) error {
	a := f.acts[key{compID, id}]
	a.Status = "done"
	e := end
	a.ActualEnd = &e
	return nil
}

func (f *fakeStore) MarkCurrent(ctx context.Context, compID string, id int64, start time.Time) error {
	a := f.acts[key{compID, id}]
	a.Status = "current"
	s := start
	a.ActualStart = &s
	return nil
}

func (f *fakeStore) RestoreCurrent(ctx context.Context, compID string, id int64) error {
	a := f.acts[key{compID, id}]
	a.Status = "current"
	a.ActualEnd = nil
	return nil
}

func (f *fakeStore) MarkPending(ctx context.Context, compID string, id int64) error {
	a := f.acts[key{compID, id}]
	a.Status = "pending"
	a.ActualStart = nil
	a.ActualEnd = nil
	a.TimerStartedAt = nil
	a.TimerHidden = false
	return nil
}

func (f *fakeStore) AddAnnouncement(ctx context.Context, compID string, roomID, activityID int64, action string, at time.Time) error {
	a, ok := f.acts[key{compID, activityID}]
	if !ok {
		return nil // INSERT ... SELECT FROM activities: nothing to log against
	}
	f.annFull = append(f.annFull, ann{compID, roomID, activityID, action, at, a.ActivityCode, a.Name})
	return nil
}

func (f *fakeStore) SetActualTimes(ctx context.Context, compID string, id int64, start, end *time.Time) error {
	a := f.acts[key{compID, id}]
	a.ActualStart, a.ActualEnd = start, end
	return nil
}

func (f *fakeStore) SetTimerStart(ctx context.Context, compID string, id int64, at *time.Time) error {
	f.acts[key{compID, id}].TimerStartedAt = at
	f.acts[key{compID, id}].TimerHidden = false
	return nil
}

func (f *fakeStore) SetTimerHidden(ctx context.Context, compID string, id int64, hidden bool) error {
	f.acts[key{compID, id}].TimerHidden = hidden
	return nil
}

func (f *fakeStore) DeleteDayMark(ctx context.Context, id int64) error {
	for i := range f.dayMarks {
		if f.dayMarks[i].ID == id {
			f.dayMarks = append(f.dayMarks[:i], f.dayMarks[i+1:]...)
			return nil
		}
	}
	return nil
}

func (f *fakeStore) UpdateActivitySchedule(ctx context.Context, compID string, a store.Activity) error {
	cur, ok := f.acts[key{compID, a.ID}]
	if !ok {
		return nil
	}
	cur.RoomID = a.RoomID
	cur.ActivityCode, cur.Name, cur.IsRound = a.ActivityCode, a.Name, a.IsRound
	cur.RoundCode, cur.GroupNumber, cur.RoundName = a.RoundCode, a.GroupNumber, a.RoundName
	cur.ScheduledStart, cur.ScheduledEnd = a.ScheduledStart, a.ScheduledEnd
	f.inSched[key{compID, a.ID}] = true
	return nil
}

func (f *fakeStore) SetInSchedule(ctx context.Context, compID string, id int64, v bool) error {
	f.inSched[key{compID, id}] = v
	return nil
}

func (f *fakeStore) DeleteActivity(ctx context.Context, compID string, id int64) error {
	delete(f.acts, key{compID, id})
	delete(f.inSched, key{compID, id})
	delete(f.notes, key{compID, id}) // cascades, like the FK
	return nil
}

func (f *fakeStore) ActivityNotes(ctx context.Context, compID string) (map[int64]store.ActivityNote, error) {
	out := map[int64]store.ActivityNote{}
	for k, n := range f.notes {
		if k.comp == compID {
			out[k.id] = n
		}
	}
	return out, nil
}

func (f *fakeStore) SetActivityNote(ctx context.Context, compID string, n store.ActivityNote) error {
	if n.Note == "" {
		delete(f.notes, key{compID, n.ActivityID})
	} else {
		f.notes[key{compID, n.ActivityID}] = n
	}
	return nil
}

func (f *fakeStore) ClearSyncGroups(ctx context.Context, compID string) error {
	for k := range f.syncG {
		if k.comp == compID {
			delete(f.syncG, k)
			delete(f.syncGRoom, k)
		}
	}
	return nil
}

func (f *fakeStore) InsertAssignment(ctx context.Context, compID string, a store.Assignment) error {
	f.asgs = append(f.asgs, asg{compID, a})
	return nil
}

func (f *fakeStore) ClearAssignments(ctx context.Context, compID string) error {
	kept := f.asgs[:0]
	for _, a := range f.asgs {
		if a.comp != compID {
			kept = append(kept, a)
		}
	}
	f.asgs = kept
	return nil
}

func (f *fakeStore) AssignmentsForActivity(ctx context.Context, compID string, activityID int64) ([]store.Assignment, error) {
	var out []store.Assignment
	for _, a := range f.asgs {
		if a.comp == compID && a.ActivityID == activityID {
			out = append(out, a.Assignment)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Role != out[j].Role {
			return out[i].Role < out[j].Role
		}
		si, sj := int32(1<<30), int32(1<<30)
		if out[i].Station != nil {
			si = *out[i].Station
		}
		if out[j].Station != nil {
			sj = *out[j].Station
		}
		if si != sj {
			return si < sj
		}
		return out[i].PersonName < out[j].PersonName
	})
	return out, nil
}

func (f *fakeStore) AddDayMark(ctx context.Context, compID string, roomID int64, action string, at time.Time) error {
	id := int64(1)
	if n := len(f.dayMarks); n > 0 {
		id = f.dayMarks[n-1].ID + 1 // not len+1: DeleteDayMark would make that collide
	}
	f.dayMarks = append(f.dayMarks, markEntry{compID, store.DayMark{
		ID: id, RoomID: roomID, Action: action, OccurredAt: at,
	}})
	return nil
}

func (f *fakeStore) SetDayMarkTime(ctx context.Context, id int64, at time.Time) error {
	for i := range f.dayMarks {
		if f.dayMarks[i].ID == id {
			f.dayMarks[i].OccurredAt = at
			return nil
		}
	}
	return nil
}

func (f *fakeStore) DayMarksForRoom(ctx context.Context, compID string, roomID int64) ([]store.DayMark, error) {
	var out []store.DayMark
	for _, m := range f.dayMarks {
		if m.comp == compID && m.RoomID == roomID {
			out = append(out, m.DayMark)
		}
	}
	return out, nil
}

func (f *fakeStore) AllDayMarks(ctx context.Context, compID string) ([]store.DayMark, error) {
	var out []store.DayMark
	for _, m := range f.dayMarks {
		if m.comp == compID {
			out = append(out, m.DayMark)
		}
	}
	return out, nil
}

func (f *fakeStore) RederiveRoomPointers(ctx context.Context, compID string) error {
	for k, r := range f.rooms {
		if k.comp != compID {
			continue
		}
		cur, _ := f.CurrentActivity(ctx, compID, k.id)
		if cur != nil {
			r.CurrentActivityID = &cur.ID
		} else {
			r.CurrentActivityID = nil
		}
	}
	return nil
}
