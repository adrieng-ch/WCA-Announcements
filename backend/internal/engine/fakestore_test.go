package engine

import (
	"context"
	"sort"
	"time"

	"wcaannounce/internal/store"
)

// fakeStore is an in-memory store.Store for engine tests. WithTx is a no-op
// wrapper (tests are single-goroutine); everything else mutates maps directly.
type fakeStore struct {
	rooms     map[int64]*store.Room
	acts      map[int64]*store.Activity
	inSched   map[int64]bool // activity id -> in_schedule (default true when absent)
	syncG     map[int64]store.SyncGroup
	syncGRoom map[int64][]int64 // sgID -> roomIDs
	asgs      []store.Assignment
	annFull   []ann
	dayMarks  []store.DayMark
	meta      map[string]string
}

type ann struct {
	roomID, activityID int64
	action             string
	at                 time.Time
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		rooms: map[int64]*store.Room{}, acts: map[int64]*store.Activity{},
		inSched: map[int64]bool{},
		syncG:   map[int64]store.SyncGroup{}, syncGRoom: map[int64][]int64{},
		meta: map[string]string{},
	}
}

func (f *fakeStore) inScheduleOf(id int64) bool {
	v, ok := f.inSched[id]
	return !ok || v
}

func (f *fakeStore) WithTx(ctx context.Context, fn func(store.Store) error) error { return fn(f) }

func (f *fakeStore) Reset(ctx context.Context) error {
	*f = *newFakeStore()
	return nil
}

func (f *fakeStore) InsertRoom(ctx context.Context, r store.Room) error {
	rr := r
	f.rooms[r.ID] = &rr
	return nil
}

func (f *fakeStore) InsertActivity(ctx context.Context, a store.Activity) error {
	aa := a
	f.acts[a.ID] = &aa
	return nil
}

func (f *fakeStore) InsertSyncGroup(ctx context.Context, g store.SyncGroup) error {
	f.syncG[g.ID] = g
	return nil
}

func (f *fakeStore) InsertSyncGroupRoom(ctx context.Context, sgID, roomID int64) error {
	f.syncGRoom[sgID] = append(f.syncGRoom[sgID], roomID)
	return nil
}

func (f *fakeStore) SetMeta(ctx context.Context, k, v string) error { f.meta[k] = v; return nil }

func (f *fakeStore) Meta(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range f.meta {
		out[k] = v
	}
	return out, nil
}

func (f *fakeStore) ListRooms(ctx context.Context) ([]store.Room, error) {
	ids := make([]int64, 0, len(f.rooms))
	for id := range f.rooms {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := make([]store.Room, 0, len(ids))
	for _, id := range ids {
		out = append(out, *f.rooms[id])
	}
	return out, nil
}

func (f *fakeStore) GetRoom(ctx context.Context, id int64) (*store.Room, error) {
	r, ok := f.rooms[id]
	if !ok {
		return nil, nil
	}
	rr := *r
	return &rr, nil
}

func (f *fakeStore) ActivityByID(ctx context.Context, id int64) (*store.Activity, error) {
	a, ok := f.acts[id]
	if !ok {
		return nil, nil
	}
	aa := *a
	return &aa, nil
}

func (f *fakeStore) roomActs(roomID int64) []*store.Activity {
	var out []*store.Activity
	for _, a := range f.acts {
		if a.RoomID == roomID {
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

func (f *fakeStore) CurrentActivity(ctx context.Context, roomID int64) (*store.Activity, error) {
	for _, a := range f.roomActs(roomID) {
		if a.Status == "current" {
			aa := *a
			return &aa, nil
		}
	}
	return nil, nil
}

func (f *fakeStore) NextPending(ctx context.Context, roomID int64) (*store.Activity, error) {
	for _, a := range f.roomActs(roomID) {
		if a.Status == "pending" && a.IsRound {
			aa := *a
			return &aa, nil
		}
	}
	return nil, nil
}

func (f *fakeStore) NextUp(ctx context.Context, roomID int64, limit int) ([]store.Activity, error) {
	var out []store.Activity
	for _, a := range f.roomActs(roomID) {
		if a.Status == "pending" && a.IsRound {
			out = append(out, *a)
			if len(out) == limit {
				break
			}
		}
	}
	return out, nil
}

func (f *fakeStore) LatestDone(ctx context.Context, roomID int64) (*store.Activity, error) {
	acts := f.roomActs(roomID)
	for i := len(acts) - 1; i >= 0; i-- {
		if acts[i].Status == "done" {
			aa := *acts[i]
			return &aa, nil
		}
	}
	return nil, nil
}

func (f *fakeStore) Counts(ctx context.Context, roomID int64) (int, int, error) {
	var done, pending int
	for _, a := range f.roomActs(roomID) {
		if !f.inScheduleOf(a.ID) || !a.IsRound {
			continue
		}
		switch a.Status {
		case "done":
			done++
		case "pending":
			pending++
		}
	}
	return done, pending, nil
}

func (f *fakeStore) NextOtherActivity(ctx context.Context, roomID int64, after time.Time) (*store.Activity, error) {
	for _, a := range f.roomActs(roomID) {
		if !a.IsRound && f.inScheduleOf(a.ID) && !a.ScheduledStart.Before(after) {
			aa := *a
			return &aa, nil
		}
	}
	return nil, nil
}

func (f *fakeStore) OverlappingOtherActivities(ctx context.Context, roomID int64, start, end time.Time) ([]store.Activity, error) {
	var out []store.Activity
	for _, a := range f.roomActs(roomID) {
		if !a.IsRound && f.inScheduleOf(a.ID) && a.ScheduledStart.Before(end) && a.ScheduledEnd.After(start) {
			out = append(out, *a)
		}
	}
	return out, nil
}

func (f *fakeStore) GroupActivityIDs(ctx context.Context, roomID int64, roundCode string) ([]int64, error) {
	var out []int64
	for _, a := range f.roomActs(roomID) {
		if a.RoundCode != nil && *a.RoundCode == roundCode && a.GroupNumber != nil {
			out = append(out, a.ID)
		}
	}
	return out, nil
}

func (f *fakeStore) SyncGroupID(ctx context.Context, roomID int64, roundCode string) (int64, bool, error) {
	for id, g := range f.syncG {
		if g.RoundCode != roundCode {
			continue
		}
		for _, rid := range f.syncGRoom[id] {
			if rid == roomID {
				return id, true, nil
			}
		}
	}
	return 0, false, nil
}

func (f *fakeStore) OtherRoomsInSyncGroup(ctx context.Context, sgID, exclude int64) ([]store.Room, error) {
	var out []store.Room
	for _, rid := range f.syncGRoom[sgID] {
		if rid == exclude {
			continue
		}
		if r, ok := f.rooms[rid]; ok {
			out = append(out, *r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (f *fakeStore) LastAnnouncement(ctx context.Context, roomID int64) (*store.LastAction, error) {
	for i := len(f.annFull) - 1; i >= 0; i-- {
		if f.annFull[i].roomID == roomID {
			return &store.LastAction{Action: f.annFull[i].action, ActivityID: f.annFull[i].activityID}, nil
		}
	}
	return nil, nil
}

func (f *fakeStore) AllActivities(ctx context.Context) ([]store.Activity, error) {
	var out []store.Activity
	for _, a := range f.acts {
		aa := *a
		aa.RoomName = f.rooms[a.RoomID].Name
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

func (f *fakeStore) OperatorLog(ctx context.Context) ([]store.LogEntry, error) {
	out := make([]store.LogEntry, 0, len(f.annFull))
	for _, e := range f.annFull {
		a := f.acts[e.activityID]
		out = append(out, store.LogEntry{
			RoomName: f.rooms[e.roomID].Name, ActivityCode: a.ActivityCode,
			ActivityName: a.Name, Action: e.action, OccurredAt: e.at,
		})
	}
	return out, nil
}

func (f *fakeStore) SetRoomPointer(ctx context.Context, roomID int64, activityID *int64) error {
	f.rooms[roomID].CurrentActivityID = activityID
	return nil
}

func (f *fakeStore) MarkDone(ctx context.Context, id int64, end time.Time) error {
	a := f.acts[id]
	a.Status = "done"
	e := end
	a.ActualEnd = &e
	return nil
}

func (f *fakeStore) MarkCurrent(ctx context.Context, id int64, start time.Time) error {
	a := f.acts[id]
	a.Status = "current"
	s := start
	a.ActualStart = &s
	return nil
}

func (f *fakeStore) RestoreCurrent(ctx context.Context, id int64) error {
	a := f.acts[id]
	a.Status = "current"
	a.ActualEnd = nil
	return nil
}

func (f *fakeStore) MarkPending(ctx context.Context, id int64) error {
	a := f.acts[id]
	a.Status = "pending"
	a.ActualStart = nil
	a.ActualEnd = nil
	return nil
}

func (f *fakeStore) AddAnnouncement(ctx context.Context, roomID, activityID int64, action string, at time.Time) error {
	f.annFull = append(f.annFull, ann{roomID, activityID, action, at})
	return nil
}

func (f *fakeStore) SetActualTimes(ctx context.Context, id int64, start, end *time.Time) error {
	a := f.acts[id]
	a.ActualStart, a.ActualEnd = start, end
	return nil
}

func (f *fakeStore) SetTimerStart(ctx context.Context, id int64, at *time.Time) error {
	f.acts[id].TimerStartedAt = at
	return nil
}

func (f *fakeStore) UpdateActivitySchedule(ctx context.Context, a store.Activity) error {
	cur, ok := f.acts[a.ID]
	if !ok {
		return nil
	}
	cur.RoomID = a.RoomID
	cur.ActivityCode, cur.Name, cur.IsRound = a.ActivityCode, a.Name, a.IsRound
	cur.RoundCode, cur.GroupNumber, cur.RoundName = a.RoundCode, a.GroupNumber, a.RoundName
	cur.ScheduledStart, cur.ScheduledEnd = a.ScheduledStart, a.ScheduledEnd
	f.inSched[a.ID] = true
	return nil
}

func (f *fakeStore) SetInSchedule(ctx context.Context, id int64, v bool) error {
	f.inSched[id] = v
	return nil
}

func (f *fakeStore) DeleteActivity(ctx context.Context, id int64) error {
	delete(f.acts, id)
	delete(f.inSched, id)
	return nil
}

func (f *fakeStore) ClearSyncGroups(ctx context.Context) error {
	f.syncG = map[int64]store.SyncGroup{}
	f.syncGRoom = map[int64][]int64{}
	return nil
}

func (f *fakeStore) InsertAssignment(ctx context.Context, a store.Assignment) error {
	f.asgs = append(f.asgs, a)
	return nil
}

func (f *fakeStore) ClearAssignments(ctx context.Context) error {
	f.asgs = nil
	return nil
}

func (f *fakeStore) AssignmentsForActivity(ctx context.Context, activityID int64) ([]store.Assignment, error) {
	var out []store.Assignment
	for _, a := range f.asgs {
		if a.ActivityID == activityID {
			out = append(out, a)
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

func (f *fakeStore) AddDayMark(ctx context.Context, roomID int64, action string, at time.Time) error {
	f.dayMarks = append(f.dayMarks, store.DayMark{
		ID: int64(len(f.dayMarks) + 1), RoomID: roomID, Action: action, OccurredAt: at,
	})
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

func (f *fakeStore) DayMarksForRoom(ctx context.Context, roomID int64) ([]store.DayMark, error) {
	var out []store.DayMark
	for _, m := range f.dayMarks {
		if m.RoomID == roomID {
			out = append(out, m)
		}
	}
	return out, nil
}

func (f *fakeStore) AllDayMarks(ctx context.Context) ([]store.DayMark, error) {
	out := make([]store.DayMark, len(f.dayMarks))
	copy(out, f.dayMarks)
	return out, nil
}

func (f *fakeStore) RederiveRoomPointers(ctx context.Context) error {
	for id, r := range f.rooms {
		cur, _ := f.CurrentActivity(ctx, id)
		if cur != nil {
			r.CurrentActivityID = &cur.ID
		} else {
			r.CurrentActivityID = nil
		}
	}
	return nil
}
