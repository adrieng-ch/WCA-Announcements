package engine

// Simulations of a whole competition against the real SwissNationals2026
// WCIF (fixtures/swissnationals2026.json): 4 rooms, 3 days, group-granularity
// rounds split across Red/Blue, a 666-r1 start mismatch in the source data.
// The engine's clock (`now`) is driven by the simulation, so every action
// happens at a realistic venue time.

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"wcaannounce/internal/store"
	"wcaannounce/internal/wcif"
)

const snID = "SwissNationals2026"

const (
	red    = int64(1)
	blue   = int64(2)
	yellow = int64(3)
	green  = int64(4)
)

var snRooms = []int64{red, blue, yellow, green}

func snRaw(t *testing.T) []byte {
	t.Helper()
	path := filepath.Join("..", "..", "fixtures", "swissnationals2026.json")
	if p := os.Getenv("SN_SIM_WCIF"); p != "" { // replay another export of the same comp
		path = p
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return b
}

// snIngest loads the real WCIF, optionally edited first (a delegate changing
// the schedule mid-competition, a clone under another id, ...).
func snIngest(t *testing.T, edit func(d map[string]any)) *wcif.Ingested {
	t.Helper()
	raw := snRaw(t)
	if edit != nil {
		var d map[string]any
		if err := json.Unmarshal(raw, &d); err != nil {
			t.Fatal(err)
		}
		edit(d)
		var err error
		if raw, err = json.Marshal(d); err != nil {
			t.Fatal(err)
		}
	}
	ing, err := wcif.Load(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("wcif.Load: %v", err)
	}
	return ing
}

func snSeeded(t *testing.T) *fakeStore {
	t.Helper()
	s := newFakeStore()
	if err := Seed(context.Background(), s, snIngest(t, nil), ""); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return s
}

// wcifRound finds a room's top-level schedule activity by code in a decoded
// WCIF. By code, not WCIF id: ids get renumbered between exports of the
// same competition, so the sims can replay any of them.
func wcifRound(t *testing.T, d map[string]any, roomID int64, code string) (room map[string]any, act map[string]any) {
	t.Helper()
	for _, v := range d["schedule"].(map[string]any)["venues"].([]any) {
		for _, r := range v.(map[string]any)["rooms"].([]any) {
			rm := r.(map[string]any)
			if int64(rm["id"].(float64)) != roomID {
				continue
			}
			for _, a := range rm["activities"].([]any) {
				if am := a.(map[string]any); am["activityCode"] == code {
					return rm, am
				}
			}
		}
	}
	t.Fatalf("no %s in room %d", code, roomID)
	return nil, nil
}

// ---- fake clock ----

type simClock struct{ t time.Time }

func useClock(t *testing.T, start time.Time) *simClock {
	c := &simClock{start}
	old := now
	now = func() time.Time { return c.t }
	t.Cleanup(func() { now = old })
	return c
}

// ---- schedule-driven operator ----

type step struct {
	at     time.Time
	room   int64
	action string // advance | finish
}

// profile shapes how a room actually runs: each round instance takes
// planned*factor, and never starts before its scheduled time or before the
// previous one ended.
type profile struct {
	factor map[int64]float64 // per room, default 1
}

func roundsOf(t *testing.T, s store.Store, compID string, room int64) []store.Activity {
	t.Helper()
	all, err := s.AllActivities(context.Background(), compID)
	if err != nil {
		t.Fatal(err)
	}
	var out []store.Activity
	for _, a := range all {
		if a.RoomID == room && a.IsRound {
			out = append(out, a)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ScheduledStart.Before(out[j].ScheduledStart) })
	return out
}

// plan turns the schedule into the clicks a careful operator would make:
// Advance straight into a contiguous next item, Finish before a gap (lunch,
// end of day) and Advance again when the next round actually starts.
//
// This WCIF schedules two groups at once on one stage (e.g. Red skewb-r1
// g1+g2 both 07:15-07:35), a source-data mistake to be fixed upstream, not
// something the app supports. To still replay it, such a slot is run by
// Advancing through every group in it at its start: all but the last read
// as 0-minute groups in the report.
func plan(t *testing.T, s store.Store, compID string, p profile) []step {
	var steps []step
	for _, room := range snRooms {
		f := p.factor[room]
		if f == 0 {
			f = 1
		}
		var prevEnd, prevSchedEnd time.Time
		for _, slot := range slotsOf(roundsOf(t, s, compID, room)) {
			a := slot[0]
			start := a.ScheduledStart
			if start.Before(prevEnd) {
				start = prevEnd
			}
			if !prevSchedEnd.IsZero() && a.ScheduledStart.After(prevSchedEnd) {
				steps = append(steps, step{prevEnd, room, "finish"})
			}
			for range slot {
				steps = append(steps, step{start, room, "advance"})
			}
			dur := time.Duration(float64(a.ScheduledEnd.Sub(a.ScheduledStart)) * f).Round(time.Second)
			prevEnd, prevSchedEnd = start.Add(dur), a.ScheduledEnd
		}
		if !prevEnd.IsZero() {
			steps = append(steps, step{prevEnd, room, "finish"})
		}
	}
	sort.SliceStable(steps, func(i, j int) bool { return steps[i].at.Before(steps[j].at) })
	return steps
}

// slotsOf groups a room's rounds that are scheduled to start together.
func slotsOf(rounds []store.Activity) [][]store.Activity {
	var out [][]store.Activity
	for _, a := range rounds {
		if n := len(out); n > 0 && out[n-1][0].ScheduledStart.Equal(a.ScheduledStart) {
			out[n-1] = append(out[n-1], a)
			continue
		}
		out = append(out, []store.Activity{a})
	}
	return out
}

type hooks struct {
	afterStep  func(st step)
	afterBatch func(at time.Time) // after every step sharing one timestamp
}

// run plays the steps like the console does: expected_current_id is
// whatever the operator's screen shows right now.
func run(t *testing.T, s store.Store, compID string, c *simClock, steps []step, h hooks) {
	t.Helper()
	ctx := context.Background()
	for i, st := range steps {
		c.t = st.at
		exp := expectedOf(t, s, compID, st.room)
		var err error
		if st.action == "advance" {
			_, err = Advance(ctx, s, compID, st.room, exp)
		} else {
			_, err = Finish(ctx, s, compID, st.room, exp)
		}
		if err != nil {
			t.Fatalf("%s room %d at %s: %v", st.action, st.room, st.at.Format(time.RFC3339), err)
		}
		if h.afterStep != nil {
			h.afterStep(st)
		}
		if h.afterBatch != nil && (i == len(steps)-1 || !steps[i+1].at.Equal(st.at)) {
			h.afterBatch(st.at)
		}
	}
}

func expectedOf(t *testing.T, s store.Store, compID string, room int64) *int64 {
	cur, err := s.CurrentActivity(context.Background(), compID, room)
	if err != nil {
		t.Fatal(err)
	}
	id := int64(0)
	if cur != nil {
		id = cur.ID
	}
	return &id
}

var zurich, _ = time.LoadLocation("Europe/Zurich")

func localDay(t time.Time) string { return t.In(zurich).Format("2006-01-02") }

// ---- invariants that must hold after ANY sequence of operator actions ----

func checkInvariants(t *testing.T, s *fakeStore, compID string) {
	t.Helper()
	checkState(t, s, compID)
	checkReports(t, s, compID)
}

// checkState: per-activity and per-room consistency, cheap enough to run
// after every click.
func checkState(t *testing.T, s *fakeStore, compID string) {
	t.Helper()
	ctx := context.Background()
	all, err := s.AllActivities(ctx, compID)
	if err != nil {
		t.Fatal(err)
	}
	current := map[int64][]int64{}
	total := map[int64]int{}
	for _, a := range all {
		// a round that ran here still counts once it left the schedule
		if a.IsRound && (s.inScheduleOf(compID, a.ID) || a.Status != "pending") {
			total[a.RoomID]++
		}
		switch a.Status {
		case "current":
			current[a.RoomID] = append(current[a.RoomID], a.ID)
			if a.ActualStart == nil || a.ActualEnd != nil {
				t.Fatalf("current %d (%s) has start=%v end=%v", a.ID, a.ActivityCode, a.ActualStart, a.ActualEnd)
			}
		case "done":
			if a.ActualStart == nil || a.ActualEnd == nil || a.ActualEnd.Before(*a.ActualStart) {
				t.Fatalf("done %d (%s) has start=%v end=%v", a.ID, a.ActivityCode, a.ActualStart, a.ActualEnd)
			}
		case "pending":
			if a.ActualStart != nil || a.ActualEnd != nil {
				t.Fatalf("pending %d (%s) carries actual times", a.ID, a.ActivityCode)
			}
			if a.TimerStartedAt != nil {
				t.Fatalf("pending %d (%s) still carries a timer from before it was reverted", a.ID, a.ActivityCode)
			}
		}
	}
	rooms, _ := s.ListRooms(ctx, compID)
	for _, r := range rooms {
		cur := current[r.ID]
		if len(cur) > 1 {
			t.Fatalf("room %s has %d current activities", r.Name, len(cur))
		}
		var want *int64
		if len(cur) == 1 {
			want = &cur[0]
		}
		if (want == nil) != (r.CurrentActivityID == nil) || (want != nil && *want != *r.CurrentActivityID) {
			t.Fatalf("room %s pointer %v, current activity %v", r.Name, r.CurrentActivityID, want)
		}
		v, err := RoomViewOf(ctx, s, compID, r.ID, 3)
		if err != nil {
			t.Fatalf("RoomViewOf: %v", err)
		}
		cnt := v.Counts.Done + v.Counts.Pending
		if v.Current != nil {
			cnt++
		}
		if cnt != total[r.ID] {
			t.Fatalf("room %s counts %+v (+current=%v) != %d in-schedule rounds", r.Name, v.Counts, v.Current != nil, total[r.ID])
		}
		if v.SiblingStatus.NextStarted != nil && v.Current == nil {
			t.Fatalf("room %s idle but warned about its next round", r.Name)
		}
		if v.DayEnded && v.Current != nil {
			t.Fatalf("room %s is running %s but reads as day ended", r.Name, v.Current.ActivityCode)
		}
		if c := v.Current; c != nil && c.TimerResumable && c.TimerStartedAt != nil {
			t.Fatalf("room %s timer both visible and resumable", r.Name)
		}
		ss := v.SiblingStatus
		if ss.InSync != (len(ss.WaitingOn) == 0 && len(ss.StartedWithoutUs) == 0) {
			t.Fatalf("room %s sibling status inconsistent: %+v", r.Name, ss)
		}
	}
}

// checkReports: the full read model plus every export renders and parses.
func checkReports(t *testing.T, s *fakeStore, compID string) {
	t.Helper()
	ctx := context.Background()
	if _, err := FullStateOf(ctx, s, compID, 3); err != nil {
		t.Fatalf("FullStateOf: %v", err)
	}
	rep, err := ScheduleReport(ctx, s, compID, now())
	if err != nil {
		t.Fatalf("ScheduleReport: %v", err)
	}
	for _, kind := range []string{"report", "log"} {
		var body string
		if kind == "report" {
			body, err = ReportCSV(ctx, s, compID, now())
		} else {
			body, err = LogCSV(ctx, s, compID)
		}
		if err != nil {
			t.Fatalf("%s csv: %v", kind, err)
		}
		rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
		if err != nil {
			t.Fatalf("%s csv does not parse: %v", kind, err)
		}
		if kind == "report" && len(rows) != len(rep.Activities)+1 {
			t.Fatalf("report csv has %d rows for %d activities", len(rows), len(rep.Activities))
		}
	}
}

// ---- simulations ----

func TestSNIngest(t *testing.T) {
	ing := snIngest(t, nil)
	if ing.CompetitionID != snID || ing.Timezone != "Europe/Zurich" {
		t.Fatalf("got %s / %s", ing.CompetitionID, ing.Timezone)
	}
	if len(ing.OperatorWCAUserIDs) != 8 {
		t.Fatalf("want the 8 delegates (organizers excluded), got %d", len(ing.OperatorWCAUserIDs))
	}
	for _, a := range ing.Assignments {
		if a.Role != "competitor" && a.Role != "scrambler" && a.Role != "runner" {
			t.Fatalf("role %q leaked through ingestion", a.Role)
		}
	}
	_, mism := wcif.BuildSyncGroups(ing)
	for _, m := range mism {
		if m.RoundCode != "666-r1" {
			t.Fatalf("unexpected mismatch %+v", m)
		}
	}
	if len(mism) != 2 {
		t.Fatalf("want 666-r1 flagged at its two different starts, got %+v", mism)
	}

	s := snSeeded(t)
	ctx := context.Background()
	rooms, _ := s.ListRooms(ctx, snID)
	if len(rooms) != 4 {
		t.Fatalf("want 4 rooms, got %d", len(rooms))
	}
	// 666-r1 starts at different times on Red/Blue -> never linked.
	for _, r := range []int64{red, blue} {
		sg, _, _ := s.SyncGroupID(ctx, snID, r, "666-r1")
		if others, _ := s.OtherRoomsInSyncGroup(ctx, snID, sg, r); len(others) != 0 {
			t.Fatalf("666-r1 should not link stages, got %+v", others)
		}
	}
	checkInvariants(t, s, snID)
}

// Everything runs exactly to schedule: no sync alarm may ever be left
// standing once a timestamp's clicks are all in, the report reads as
// complete with zero deltas, and each room gets one day_end per day.
func TestSNOnTime(t *testing.T) {
	s := snSeeded(t)
	c := useClock(t, time.Time{})
	ctx := context.Background()
	steps := plan(t, s, snID, profile{})
	run(t, s, snID, c, steps, hooks{afterBatch: func(at time.Time) {
		for _, r := range snRooms {
			ss, err := SiblingStatusOf(ctx, s, snID, r)
			if err != nil {
				t.Fatal(err)
			}
			if !ss.InSync {
				t.Fatalf("%s: room %d out of sync while everything is on time: %+v", at.In(zurich).Format("Mon 15:04"), r, ss)
			}
		}
	}})
	checkInvariants(t, s, snID)

	rep, err := ScheduleReport(ctx, s, snID, now())
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Complete || rep.Overall.StillRunning != 0 {
		t.Fatalf("report not complete: %+v", rep.Overall)
	}
	parallel := 0
	for _, a := range rep.Activities {
		if !a.IsRound {
			continue
		}
		if !a.Ran {
			t.Fatalf("%s %s never ran", a.Room, a.Name)
		}
		if *a.StartDeltaMin != 0 {
			t.Fatalf("%s %s: start delta %v", a.Room, a.Name, *a.StartDeltaMin)
		}
		if *a.ActualDurationMin == 0 {
			parallel++ // first group(s) of a simultaneous slot, see plan()
		} else if *a.DurationDeltaMin != 0 {
			t.Fatalf("%s %s: duration delta %v", a.Room, a.Name, *a.DurationDeltaMin)
		}
	}
	t.Logf("%d groups ran in parallel with another group on the same stage and report a 0-minute duration", parallel)
	for _, r := range snRooms {
		days := map[string]bool{}
		for _, a := range roundsOf(t, s, snID, r) {
			days[localDay(a.ScheduledStart)] = true
		}
		marks, _ := s.DayMarksForRoom(ctx, snID, r)
		ends := 0
		for _, m := range marks {
			if m.Action == "day_end" {
				ends++
			}
		}
		if ends != len(days) {
			t.Fatalf("room %d: %d day_end marks for %d competition days", r, ends, len(days))
		}
	}
}

// Red Stage runs 25% slow all weekend. Blue, on time, has to start shared
// rounds before Red gets there: Blue must see "waiting on Red" and Red
// "Blue has already started", and both must clear once Red catches up.
func TestSNRedRunsLate(t *testing.T) {
	s := snSeeded(t)
	c := useClock(t, time.Time{})
	ctx := context.Background()
	var blueWaited, redBehind, redNext int
	steps := plan(t, s, snID, profile{factor: map[int64]float64{red: 1.25}})
	run(t, s, snID, c, steps, hooks{afterBatch: func(time.Time) {
		b, _ := SiblingStatusOf(ctx, s, snID, blue)
		r, _ := SiblingStatusOf(ctx, s, snID, red)
		if len(b.WaitingOn) > 0 {
			blueWaited++
		}
		if len(r.StartedWithoutUs) > 0 {
			redBehind++
		}
		if ns := r.NextStarted; ns != nil {
			redNext++
			if len(ns.Rooms) != 1 || ns.Rooms[0] != "Blue Stage" {
				t.Fatalf("Red's next round started by %v, want Blue", ns.Rooms)
			}
		}
		// The side rooms run their own pair on time and never involve Red.
		for _, side := range []int64{yellow, green} {
			if ss, _ := SiblingStatusOf(ctx, s, snID, side); !ss.InSync {
				t.Fatalf("side room %d out of sync: %+v", side, ss)
			}
		}
	}})
	// Red hears "Blue has already started X" while idle with X next
	// (StartedWithoutUs) or while still running the round before X
	// (NextStarted).
	if blueWaited == 0 || redNext == 0 {
		t.Fatalf("slow Red: Blue waited %d batches, Red warned about its next round %d", blueWaited, redNext)
	}
	t.Logf("batches with Blue waiting on Red: %d, Red told (idle): %d, Red told (next round): %d", blueWaited, redBehind, redNext)
	checkInvariants(t, s, snID)

	rep, _ := ScheduleReport(ctx, s, snID, now())
	if rep.Overall.BiggestSlip == nil || rep.Overall.BiggestSlip.Room != "Red Stage" {
		t.Fatalf("biggest slip should be on Red: %+v", rep.Overall.BiggestSlip)
	}
	for _, rs := range rep.Rooms {
		late := rs.StartDelta != nil && rs.StartDelta.MaxMin > 0
		if (rs.Room == "Red Stage") != late {
			t.Fatalf("%s start delta %+v", rs.Room, rs.StartDelta)
		}
	}
	// Once Red's done, nobody is out of sync any more.
	for _, r := range snRooms {
		if ss, _ := SiblingStatusOf(ctx, s, snID, r); !ss.InSync {
			t.Fatalf("room %d still out of sync after the competition: %+v", r, ss)
		}
	}
}

// Every time a stage closes its day, the operator immediately hits "Undo end
// of day" and then finishes again. The end result must be indistinguishable
// from never having undone (bar the revert entries in the log).
func TestSNUndoEveryEndOfDay(t *testing.T) {
	s := snSeeded(t)
	c := useClock(t, time.Time{})
	ctx := context.Background()
	undone := 0
	run(t, s, snID, c, plan(t, s, snID, profile{}), hooks{afterStep: func(st step) {
		if st.action != "finish" {
			return
		}
		if ended, _ := RoomDayEnded(ctx, s, snID, st.room); !ended {
			return
		}
		finished, _ := s.LatestDone(ctx, snID, st.room)
		v, _ := RoomViewOf(ctx, s, snID, st.room, 1)
		if !v.CanRevert {
			t.Fatalf("room %d: end of day not undoable", st.room)
		}
		if _, err := Revert(ctx, s, snID, st.room, expectedOf(t, s, snID, st.room)); err != nil {
			t.Fatalf("undo end of day: %v", err)
		}
		cur, _ := s.CurrentActivity(ctx, snID, st.room)
		if cur == nil || cur.ID != finished.ID || cur.ActualEnd != nil {
			t.Fatalf("undo should reopen %s, got %+v", finished.ActivityCode, cur)
		}
		if ended, _ := RoomDayEnded(ctx, s, snID, st.room); ended {
			t.Fatalf("room %d still day-ended after undo", st.room)
		}
		checkInvariants(t, s, snID)
		if _, err := Finish(ctx, s, snID, st.room, expectedOf(t, s, snID, st.room)); err != nil {
			t.Fatalf("re-finish: %v", err)
		}
		undone++
	}})
	// Red/Blue: 3 days each, Yellow/Green: Saturday only.
	if undone != 8 {
		t.Fatalf("undid %d ends of day, want 8", undone)
	}
	for _, r := range snRooms {
		marks, _ := s.DayMarksForRoom(ctx, snID, r)
		for i, m := range marks {
			if want := []string{"day_end", "day_start"}[i%2]; m.Action != want {
				t.Fatalf("room %d marks out of order after undos: %+v", r, marks)
			}
		}
	}
	checkInvariants(t, s, snID)
}

// Friday is played, then Red's operator panics and undoes every click of
// the day. Red must end up exactly as seeded; Blue must not move at all.
func TestSNRevertWholeDay(t *testing.T) {
	s := snSeeded(t)
	c := useClock(t, time.Time{})
	ctx := context.Background()
	var friday []step
	for _, st := range plan(t, s, snID, profile{}) {
		if localDay(st.at) == "2026-10-16" {
			friday = append(friday, st)
		}
	}
	run(t, s, snID, c, friday, hooks{})
	blueBefore, _ := RoomViewOf(ctx, s, snID, blue, 3)

	reverts := 0
	for {
		c.t = c.t.Add(time.Minute)
		_, err := Revert(ctx, s, snID, red, expectedOf(t, s, snID, red))
		if errors.Is(err, ErrNothingToRevert) {
			break
		}
		if err != nil {
			t.Fatalf("revert #%d: %v", reverts+1, err)
		}
		reverts++
		checkInvariants(t, s, snID)
		if reverts > 500 {
			t.Fatal("revert never bottoms out")
		}
	}
	for _, a := range roundsOf(t, s, snID, red) {
		if a.Status != "pending" {
			t.Fatalf("after undoing Friday, %s is %s", a.ActivityCode, a.Status)
		}
	}
	if ended, _ := RoomDayEnded(ctx, s, snID, red); ended {
		t.Fatal("Red still reads as day-ended after undoing everything")
	}
	blueAfter, _ := RoomViewOf(ctx, s, snID, blue, 3)
	if blueBefore.Counts != blueAfter.Counts || blueBefore.DayEnded != blueAfter.DayEnded {
		t.Fatalf("Blue changed: %+v -> %+v", blueBefore.Counts, blueAfter.Counts)
	}
}

// Multi-blind attempt on the Yellow Side Room: the delegate starts a 1h
// timer, someone hits clear by accident 10 minutes in, and it's resumed 5
// minutes later: it must show the original start (50 min left at t+10).
func TestSNTimerAccidentalClear(t *testing.T) {
	s := snSeeded(t)
	ctx := context.Background()
	start := mustTime(t, "2026-10-17T14:30:00Z")
	c := useClock(t, start)
	var mbf *store.Activity
	for {
		res, err := Advance(ctx, s, snID, yellow, expectedOf(t, s, snID, yellow))
		if err != nil {
			t.Fatalf("advance to multi: %v", err)
		}
		if strings.HasPrefix(res.ActivityCode, "333mbf") {
			mbf, _ = s.ActivityByID(ctx, snID, res.ActivityID)
			break
		}
	}
	tr, err := StartTimer(ctx, s, snID, yellow, &mbf.ID)
	if err != nil {
		t.Fatal(err)
	}
	c.t = start.Add(10 * time.Minute)
	if _, err := ClearTimer(ctx, s, snID, yellow, &mbf.ID); err != nil {
		t.Fatal(err)
	}
	v, _ := RoomViewOf(ctx, s, snID, yellow, 1)
	if v.Current.TimerStartedAt != nil || !v.Current.TimerResumable {
		t.Fatalf("cleared timer should be hidden but resumable: %+v", v.Current)
	}
	// the TV (StageDisplay) reads the same view: nothing to show while cleared
	c.t = start.Add(15 * time.Minute)
	rr, err := ResumeTimer(ctx, s, snID, yellow, &mbf.ID)
	if err != nil {
		t.Fatal(err)
	}
	if *rr.TimerStartedAt != *tr.TimerStartedAt {
		t.Fatalf("resumed at %s, original %s", *rr.TimerStartedAt, *tr.TimerStartedAt)
	}
	started, _ := time.Parse(time.RFC3339Nano, *rr.TimerStartedAt)
	if left := time.Hour - now().Sub(started); left != 45*time.Minute {
		t.Fatalf("want 45 min left after resume at +15, got %s", left)
	}
	// resume twice is harmless, clear+start gives a fresh hour
	if _, err := ResumeTimer(ctx, s, snID, yellow, &mbf.ID); err != nil {
		t.Fatal(err)
	}
	ClearTimer(ctx, s, snID, yellow, &mbf.ID)
	fresh, _ := StartTimer(ctx, s, snID, yellow, &mbf.ID)
	if *fresh.TimerStartedAt != iso(now()) {
		t.Fatalf("fresh start should be now, got %s", *fresh.TimerStartedAt)
	}
	// a room with no timer ever started has nothing to resume
	Advance(ctx, s, snID, green, nil)
	if _, err := ResumeTimer(ctx, s, snID, green, nil); !errors.Is(err, ErrNoTimerToResume) {
		t.Fatalf("want ErrNoTimerToResume, got %v", err)
	}
	checkInvariants(t, s, snID)
}

// A timer started on a group that's then un-advanced must not reappear
// when the group is advanced into again later.
func TestSNTimerDoesNotSurviveRevert(t *testing.T) {
	s := snSeeded(t)
	ctx := context.Background()
	useClock(t, mustTime(t, "2026-10-16T07:15:00Z"))
	adv, _ := Advance(ctx, s, snID, red, nil)
	StartTimer(ctx, s, snID, red, &adv.ActivityID)
	if _, err := Revert(ctx, s, snID, red, &adv.ActivityID); err != nil {
		t.Fatal(err)
	}
	again, _ := Advance(ctx, s, snID, red, expectedOf(t, s, snID, red))
	v, _ := RoomViewOf(ctx, s, snID, red, 1)
	if again.ActivityID != adv.ActivityID || v.Current.TimerStartedAt != nil || v.Current.TimerResumable {
		t.Fatalf("stale timer came back: %+v", v.Current)
	}
}

// Two consoles on Red Stage: the second one clicks Advance on a stale view.
func TestSNTwoDevices(t *testing.T) {
	s := snSeeded(t)
	ctx := context.Background()
	useClock(t, mustTime(t, "2026-10-16T07:15:00Z"))
	Advance(ctx, s, snID, red, nil)
	seen := expectedOf(t, s, snID, red) // both devices show this
	if _, err := Advance(ctx, s, snID, red, seen); err != nil {
		t.Fatal(err)
	}
	before, _ := s.CurrentActivity(ctx, snID, red)
	for _, op := range []func() error{
		func() error { _, err := Advance(ctx, s, snID, red, seen); return err },
		func() error { _, err := Finish(ctx, s, snID, red, seen); return err },
		func() error { _, err := Revert(ctx, s, snID, red, seen); return err },
		func() error { _, err := StartTimer(ctx, s, snID, red, seen); return err },
	} {
		if err := op(); !errors.Is(err, ErrStaleView) {
			t.Fatalf("stale device: want ErrStaleView, got %v", err)
		}
	}
	after, _ := s.CurrentActivity(ctx, snID, red)
	if after.ID != before.ID {
		t.Fatal("stale click moved the stage")
	}
}

// The delegate fixes the 666-r1 mismatch in the WCA editor on Friday
// morning (Blue now starts it at 11:05 too) and re-syncs mid-competition.
func TestSNReconcileFixesMismatch(t *testing.T) {
	s := snSeeded(t)
	c := useClock(t, time.Time{})
	ctx := context.Background()
	var morning []step
	for _, st := range plan(t, s, snID, profile{}) {
		if st.at.Before(mustTime(t, "2026-10-16T08:00:00Z")) {
			morning = append(morning, st)
		}
	}
	run(t, s, snID, c, morning, hooks{})
	doneBefore := doneTimes(t, s)

	fixed := snIngest(t, func(d map[string]any) {
		_, redSix := wcifRound(t, d, red, "666-r1")
		_, a := wcifRound(t, d, blue, "666-r1") // 08:30-09:35
		start := mustTime(t, redSix["startTime"].(string))
		a["startTime"] = start.Format(time.RFC3339)
		for i, g := range a["childActivities"].([]any) {
			gm := g.(map[string]any)
			gm["startTime"] = start.Add(time.Duration(i) * 10 * time.Minute).Format(time.RFC3339)
			gm["endTime"] = start.Add(time.Duration(i+1) * 10 * time.Minute).Format(time.RFC3339)
		}
	})
	res, err := Reconcile(ctx, s, snID, fixed, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ScheduleErrors) != 0 || res.Updated == 0 || res.Added != 0 || res.Removed != 0 {
		t.Fatalf("reconcile result %+v", res)
	}
	sg, ok, _ := s.SyncGroupID(ctx, snID, red, "666-r1")
	others, _ := s.OtherRoomsInSyncGroup(ctx, snID, sg, red)
	if !ok || len(others) != 1 || others[0].ID != blue {
		t.Fatalf("666-r1 should now link Red and Blue, got %+v", others)
	}
	assertTimesKept(t, s, doneBefore)
	checkInvariants(t, s, snID)
}

// Saturday lunch: the delegate drops a done group (skewb-r1 g4 already ran
// Friday on Red), drops a pending Sunday group and adds an FMC round at the
// end of Sunday. Then the rest of the competition is played on the new
// schedule.
func TestSNReconcileEditsThenFinish(t *testing.T) {
	s := snSeeded(t)
	c := useClock(t, time.Time{})
	ctx := context.Background()
	all := plan(t, s, snID, profile{})
	cut := mustTime(t, "2026-10-17T10:40:00Z")
	var before []step
	for _, st := range all {
		if st.at.Before(cut) {
			before = append(before, st)
		}
	}
	run(t, s, snID, c, before, hooks{})
	doneBefore := doneTimes(t, s)

	var droppedDone, droppedPending float64
	edited := snIngest(t, func(d map[string]any) {
		_, skewb := wcifRound(t, d, red, "skewb-r1") // Friday
		kids := skewb["childActivities"].([]any)
		droppedDone = kids[len(kids)-1].(map[string]any)["id"].(float64)
		skewb["childActivities"] = kids[:len(kids)-1]

		_, four := wcifRound(t, d, red, "444-r1") // Sunday
		kids = four["childActivities"].([]any)
		droppedPending = kids[len(kids)-1].(map[string]any)["id"].(float64)
		four["childActivities"] = kids[:len(kids)-1]

		room, _ := wcifRound(t, d, red, "other-awards") // Sunday
		room["activities"] = append(room["activities"].([]any), map[string]any{
			"id": 9001.0, "name": "3x3x3 Fewest Moves, Round 1", "activityCode": "333fm-r1",
			"startTime": "2026-10-18T16:30:00Z", "endTime": "2026-10-18T17:30:00Z",
			"childActivities": []any{}, "extensions": []any{},
		})
	})
	res, err := Reconcile(ctx, s, snID, edited, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 1 || res.Removed != 1 || res.Orphaned != 1 {
		t.Fatalf("reconcile result %+v", res)
	}
	if a, _ := s.ActivityByID(ctx, snID, int64(droppedPending)); a != nil {
		t.Fatal("dropped pending group should be deleted")
	}
	if a, _ := s.ActivityByID(ctx, snID, int64(droppedDone)); a == nil || a.Status != "done" || s.inScheduleOf(snID, a.ID) {
		t.Fatalf("dropped done group should stay done, out of schedule: %+v", a)
	}
	assertTimesKept(t, s, doneBefore)
	checkInvariants(t, s, snID)

	// play the rest of the competition on the edited schedule
	var rest []step
	for _, st := range plan(t, s, snID, profile{}) {
		if !st.at.Before(cut) {
			rest = append(rest, st)
		}
	}
	run(t, s, snID, c, rest, hooks{})
	checkInvariants(t, s, snID)
	fm, _ := s.ActivityByID(ctx, snID, 9001)
	if fm == nil || fm.Status != "done" {
		t.Fatalf("the added FMC round should have run: %+v", fm)
	}
	rep, _ := ScheduleReport(ctx, s, snID, now())
	if !rep.Complete {
		t.Fatalf("report incomplete: %+v", rep.Overall)
	}
}

type times struct{ start, end *time.Time }

func doneTimes(t *testing.T, s *fakeStore) map[int64]times {
	all, _ := s.AllActivities(context.Background(), snID)
	out := map[int64]times{}
	for _, a := range all {
		if a.Status != "pending" {
			out[a.ID] = times{a.ActualStart, a.ActualEnd}
		}
	}
	return out
}

func assertTimesKept(t *testing.T, s *fakeStore, before map[int64]times) {
	t.Helper()
	for id, tm := range before {
		a, _ := s.ActivityByID(context.Background(), snID, id)
		if a == nil || !eqTime(a.ActualStart, tm.start) || !eqTime(a.ActualEnd, tm.end) {
			t.Fatalf("reconcile lost actual times of %d", id)
		}
	}
}

func eqTime(a, b *time.Time) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && a.Equal(*b))
}

// Swiss Nationals loaded twice under different ids (WCIF ids collide 1:1)
// plus the groups demo: running one must never touch the others.
func TestSNMultiCompetition(t *testing.T) {
	s := snSeeded(t)
	ctx := context.Background()
	c := useClock(t, time.Time{})
	const twin = "SwissNationals2026Twin"
	if err := Seed(ctx, s, snIngest(t, func(d map[string]any) { d["id"] = twin }), ""); err != nil {
		t.Fatal(err)
	}
	if err := Seed(ctx, s, loadFixture(t), ""); err != nil {
		t.Fatal(err)
	}
	run(t, s, snID, c, plan(t, s, snID, profile{}), hooks{})
	for _, comp := range []string{twin, testCompID} {
		all, _ := s.AllActivities(ctx, comp)
		for _, a := range all {
			if a.Status != "pending" {
				t.Fatalf("%s activity %d moved to %s", comp, a.ID, a.Status)
			}
		}
		for _, r := range []int64{1, 2} {
			if marks, _ := s.DayMarksForRoom(ctx, comp, r); len(marks) != 0 {
				t.Fatalf("%s room %d got day marks %+v", comp, r, marks)
			}
		}
	}
	// reseeding the twin leaves the finished competition alone
	if err := Seed(ctx, s, snIngest(t, func(d map[string]any) { d["id"] = twin }), ""); err != nil {
		t.Fatal(err)
	}
	rep, _ := ScheduleReport(ctx, s, snID, now())
	if !rep.Complete {
		t.Fatal("reseeding another competition wiped this one")
	}
	if _, err := Reconcile(ctx, s, snID, snIngest(t, func(d map[string]any) { d["id"] = twin }), ""); !errors.Is(err, ErrDifferentCompetition) {
		t.Fatalf("want ErrDifferentCompetition, got %v", err)
	}
	checkInvariants(t, s, snID)
	checkInvariants(t, s, twin)
}

// Random operators mashing every button on every room: sessions of 400
// clicks, state checked after each click, reports every 25 clicks. ~0.45s a
// session; crank it up with e.g. SN_SIM_SESSIONS=2000 go test -run Random
// (SN_SIM_SEED_START shards seeds across parallel processes).
func TestSNRandomOperators(t *testing.T) {
	sessions, clicks := simSessions(t, 30)
	for seed := simSeedStart(); seed < simSeedStart()+sessions; seed++ {
		rng := rand.New(rand.NewSource(int64(seed)))
		s := snSeeded(t)
		c := useClock(t, mustTime(t, "2026-10-16T06:00:00Z"))
		var trail []string
		for i := 0; i < clicks; i++ {
			randomClick(t, rng, s, c, seed, i, &trail)
			withTrail(t, seed, trail, func() {
				checkState(t, s, snID)
				if i%25 == 24 {
					checkReports(t, s, snID)
				}
			})
		}
	}
}

func simSessions(t *testing.T, def int) (sessions, clicks int) {
	sessions, clicks = def, 400
	if testing.Short() {
		sessions = 5
	}
	if n, err := strconv.Atoi(os.Getenv("SN_SIM_SESSIONS")); err == nil {
		sessions = n
	}
	return sessions, clicks
}

func simSeedStart() int {
	n, _ := strconv.Atoi(os.Getenv("SN_SIM_SEED_START"))
	return n
}

// withTrail runs checks, dumping the session's click trail if one fails.
func withTrail(t *testing.T, seed int, trail []string, check func()) {
	t.Helper()
	defer func() {
		if t.Failed() {
			t.Logf("seed %d, trail:\n%s", seed, strings.Join(trail, "\n"))
		}
	}()
	check()
}

var randomClickOK = []error{ErrNoNextActivity, ErrNoCurrentActivity, ErrNothingToRevert, ErrStaleView,
	ErrCannotAdjust, ErrNoTimerToResume, ErrDayAlreadyEnded, ErrDayNotEnded, ErrNoDayMarks}

// randomClick moves the clock on and presses one random button on one
// random room, sometimes from a device whose view is stale.
func randomClick(t *testing.T, rng *rand.Rand, s *fakeStore, c *simClock, seed, i int, trail *[]string) {
	t.Helper()
	ctx := context.Background()
	c.t = c.t.Add(time.Duration(rng.Intn(20)) * time.Minute)
	room := snRooms[rng.Intn(len(snRooms))]
	exp := expectedOf(t, s, snID, room)
	if rng.Intn(20) == 0 {
		stale := *exp + 1 // a second device that's behind
		exp = &stale
	}
	var name string
	var err error
	switch n := rng.Intn(100); {
	case n < 40:
		name = "advance"
		_, err = Advance(ctx, s, snID, room, exp)
	case n < 50:
		name = "finish"
		_, err = Finish(ctx, s, snID, room, exp)
	case n < 65:
		name = "revert"
		_, err = Revert(ctx, s, snID, room, exp)
	case n < 70:
		name = "timer_start"
		_, err = StartTimer(ctx, s, snID, room, exp)
	case n < 75:
		name = "timer_clear"
		_, err = ClearTimer(ctx, s, snID, room, exp)
	case n < 80:
		name = "timer_resume"
		_, err = ResumeTimer(ctx, s, snID, room, exp)
	case n < 90:
		name = "adjust"
		all, _ := s.AllActivities(ctx, snID)
		a := all[rng.Intn(len(all))]
		st := c.t.Add(-time.Duration(rng.Intn(120)) * time.Minute)
		var en *time.Time
		if a.Status == "done" || rng.Intn(4) == 0 {
			e := st.Add(time.Duration(rng.Intn(90)-10) * time.Minute) // sometimes before start
			en = &e
		}
		_, err = AdjustTimes(ctx, s, snID, a.ID, &st, en)
	default: // manual MarkDayEnd/Start aren't reachable from the UI
		name = "adjust_day_mark"
		_, err = AdjustDayMark(ctx, s, snID, room, c.t)
	}
	*trail = append(*trail, fmt.Sprintf("%s(room %d)=%v", name, room, err))
	if err != nil && !isOneOf(err, randomClickOK) {
		t.Fatalf("seed %d click %d: unexpected error\n%s", seed, i, strings.Join(*trail, "\n"))
	}
}

func isOneOf(err error, targets []error) bool {
	for _, t := range targets {
		if errors.Is(err, t) {
			return true
		}
	}
	return false
}

// Red closes Friday, the delegate corrects the last round's end time on the
// report page, then realises the day wasn't actually over: undo must still
// be possible.
func TestSNUndoEndOfDayAfterAdjust(t *testing.T) {
	s := snSeeded(t)
	c := useClock(t, time.Time{})
	ctx := context.Background()
	var friday []step
	for _, st := range plan(t, s, snID, profile{}) {
		if localDay(st.at) == "2026-10-16" && st.room == red {
			friday = append(friday, st)
		}
	}
	run(t, s, snID, c, friday, hooks{})
	last, _ := s.LatestDone(ctx, snID, red)
	end := last.ActualEnd.Add(-3 * time.Minute)
	if _, err := AdjustTimes(ctx, s, snID, last.ID, last.ActualStart, &end); err != nil {
		t.Fatal(err)
	}
	if v, _ := RoomViewOf(ctx, s, snID, red, 1); !v.CanRevert {
		t.Fatal("correcting a time made the end of day un-undoable")
	}
	if _, err := Revert(ctx, s, snID, red, expectedOf(t, s, snID, red)); err != nil {
		t.Fatalf("undo end of day after adjust: %v", err)
	}
	checkInvariants(t, s, snID)
}
