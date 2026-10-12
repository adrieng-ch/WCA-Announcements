package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"wcaannounce/internal/wcif"
)

func TestAdjustTimes(t *testing.T) {
	s := seeded(t)
	ctx := context.Background()
	a := int64(1)

	first, _ := Advance(ctx, s, testCompID, a, nil) // -> current, actual_start = now

	// pending activity -> refused
	np, _ := s.NextPending(ctx, testCompID, a)
	if _, err := AdjustTimes(ctx, s, testCompID, np.ID, ptime(t, "2026-01-10T08:31:00Z"), nil); !errors.Is(err, ErrCannotAdjust) {
		t.Fatalf("adjusting a pending activity should fail: %v", err)
	}

	// missing activity -> 404-ish
	if _, err := AdjustTimes(ctx, s, testCompID, 999999, ptime(t, "2026-01-10T08:00:00Z"), nil); !errors.Is(err, ErrActivityNotFound) {
		t.Fatalf("want ErrActivityNotFound, got %v", err)
	}

	// current activity: correct the start
	want := ptime(t, "2026-01-10T08:02:00Z")
	if _, err := AdjustTimes(ctx, s, testCompID, first.ActivityID, want, nil); err != nil {
		t.Fatalf("adjust current: %v", err)
	}
	got, _ := s.ActivityByID(ctx, testCompID, first.ActivityID)
	if got.ActualStart == nil || !got.ActualStart.Equal(*want) {
		t.Fatalf("actual_start = %v, want %v", got.ActualStart, want)
	}

	// end before start on a finished activity -> refused
	Advance(ctx, s, testCompID, a, nil) // first is now done
	if _, err := AdjustTimes(ctx, s, testCompID, first.ActivityID,
		ptime(t, "2026-01-10T09:00:00Z"), ptime(t, "2026-01-10T08:00:00Z")); !errors.Is(err, ErrCannotAdjust) {
		t.Fatalf("end<start should fail: %v", err)
	}

	// the adjust actions are in the operator log
	rep, _ := ScheduleReport(ctx, s, testCompID, time.Time{})
	adjusts := 0
	for _, e := range rep.OperatorLog {
		if e.Action == "adjust" {
			adjusts++
		}
	}
	if adjusts != 1 {
		t.Fatalf("want 1 'adjust' log entry, got %d", adjusts)
	}
}

func TestTimer(t *testing.T) {
	s := seeded(t)
	ctx := context.Background()
	a := int64(1)

	// no current activity -> refused
	if _, err := StartTimer(ctx, s, testCompID, a, nil); !errors.Is(err, ErrNoCurrentActivity) {
		t.Fatalf("starting a timer with nothing current should fail: %v", err)
	}

	adv, _ := Advance(ctx, s, testCompID, a, nil)
	res, err := StartTimer(ctx, s, testCompID, a, nil)
	if err != nil {
		t.Fatalf("StartTimer: %v", err)
	}
	if res.ActivityID != adv.ActivityID || res.TimerStartedAt == nil {
		t.Fatalf("want started timer on %d, got %+v", adv.ActivityID, res)
	}
	got, _ := s.ActivityByID(ctx, testCompID, adv.ActivityID)
	if got.TimerStartedAt == nil {
		t.Fatalf("timer_started_at not persisted")
	}

	// stale expected_current_id -> refused, same as advance/finish/revert
	other := int64(999)
	if _, err := StartTimer(ctx, s, testCompID, a, &other); !errors.Is(err, ErrStaleView) {
		t.Fatalf("want ErrStaleView, got %v", err)
	}

	cres, err := ClearTimer(ctx, s, testCompID, a, nil)
	if err != nil {
		t.Fatalf("ClearTimer: %v", err)
	}
	if cres.TimerStartedAt != nil {
		t.Fatalf("ClearTimer should report a nil timer_started_at, got %v", *cres.TimerStartedAt)
	}
	view, _ := RoomViewOf(ctx, s, testCompID, a, 1)
	if view.Current.TimerStartedAt != nil || !view.Current.TimerResumable {
		t.Fatalf("cleared timer should be hidden but resumable: %+v", view.Current)
	}

	// resuming restores the ORIGINAL start time, as if never cleared
	rres, err := ResumeTimer(ctx, s, testCompID, a, nil)
	if err != nil {
		t.Fatalf("ResumeTimer: %v", err)
	}
	if rres.TimerStartedAt == nil || *rres.TimerStartedAt != *res.TimerStartedAt {
		t.Fatalf("resumed timer = %v, want original %s", rres.TimerStartedAt, *res.TimerStartedAt)
	}
	view, _ = RoomViewOf(ctx, s, testCompID, a, 1)
	if view.Current.TimerStartedAt == nil || view.Current.TimerResumable {
		t.Fatalf("resumed timer should be visible again: %+v", view.Current)
	}

	// advancing past the activity leaves no timer on the new current one
	Advance(ctx, s, testCompID, a, nil)
	cur, _ := s.CurrentActivity(ctx, testCompID, a)
	if cur.TimerStartedAt != nil {
		t.Fatalf("new current activity should not inherit a timer")
	}
}

func TestReconcile(t *testing.T) {
	s := seeded(t)
	ctx := context.Background()
	a := int64(1)

	Advance(ctx, s, testCompID, a, nil) // 333-r1-g1 -> done ... wait, current
	Advance(ctx, s, testCompID, a, nil) // g1 done, 333-r1-g3 (id 1003) current

	if cur, _ := s.CurrentActivity(ctx, testCompID, a); cur == nil || cur.ID != 1003 {
		t.Fatalf("expected 1003 current, got %v", cur)
	}

	// Build the "edited schedule": on Stage A drop g3 (id 1003, currently
	// running) and 444-r1-g3 (id 1012, pending), and add a new 333-r1-g5.
	ing := loadFixture(t)
	roomA := &ing.Rooms[0]
	g5num := 5
	kept := roomA.Activities[:0]
	for _, act := range roomA.Activities {
		if act.ID == 1003 || act.ID == 1012 {
			continue
		}
		kept = append(kept, act)
	}
	roomA.Activities = append(kept, wcif.ScheduledActivity{
		ID: 9001, ActivityCode: "333-r1-g5", Name: "3x3x3 Cube, Round 1, Group 5",
		RoomID: roomA.RoomID, RoomName: roomA.RoomName,
		StartUTC: mustTime(t, "2026-01-10T08:30:00Z"), EndUTC: mustTime(t, "2026-01-10T09:00:00Z"),
		IsRound: true, EventID: "333", RoundNumber: 1, GroupNumber: &g5num,
		RoundCode: "333-r1", RoundName: "3x3x3 Cube, Round 1",
	})

	res, err := Reconcile(ctx, s, testCompID, ing, "")
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if res.Removed != 1 || res.Orphaned != 1 || res.Added != 1 {
		t.Fatalf("res = %+v (want removed 1, orphaned 1, added 1)", res)
	}

	// The running round was orphaned but is still current.
	if cur, _ := s.CurrentActivity(ctx, testCompID, a); cur == nil || cur.ID != 1003 {
		t.Fatalf("orphaned round should still be current, got %v", cur)
	}
	// New group is now the next pending on Stage A.
	if np, _ := s.NextPending(ctx, testCompID, a); np == nil || np.ID != 9001 {
		t.Fatalf("next pending should be the new 9001, got %v", np)
	}
	// The deleted pending activity is gone.
	if got, _ := s.ActivityByID(ctx, testCompID, 1012); got != nil {
		t.Fatalf("1012 should have been deleted")
	}
	// Counts exclude the orphaned round; done=1 (g1), pending = 9001 + 444-r1-g1.
	done, pending, _ := s.Counts(ctx, testCompID, a)
	if done != 1 || pending != 2 {
		t.Fatalf("counts = %d done / %d pending, want 1 / 2", done, pending)
	}
	// The orphaned round is still in the report (it ran).
	rep, _ := ScheduleReport(ctx, s, testCompID, time.Time{})
	found := false
	for _, act := range rep.Activities {
		if act.ActivityCode == "333-r1-g3" {
			found = true
		}
	}
	if !found {
		t.Fatal("orphaned 333-r1-g3 should still appear in the report")
	}

	// Wrong competition is rejected.
	other := loadFixture(t)
	other.CompetitionID = "SomethingElse2027"
	if _, err := Reconcile(ctx, s, testCompID, other, ""); !errors.Is(err, ErrDifferentCompetition) {
		t.Fatalf("want ErrDifferentCompetition, got %v", err)
	}
}

func TestAssignmentsOnDisplay(t *testing.T) {
	s := seeded(t)
	ctx := context.Background()

	// Stage A's first group (333-r1-g1, id 1002) has the fixture assignments.
	Advance(ctx, s, testCompID, 1, nil)
	v, err := RoomViewOf(ctx, s, testCompID, 1, 3)
	if err != nil {
		t.Fatalf("room view: %v", err)
	}
	if v.Assignments == nil {
		t.Fatal("expected assignments for the current group")
	}
	if got := names(v.Assignments.Competitors); !eq(got, []string{"Alex Ashby", "Cody Competitor"}) {
		t.Fatalf("competitors = %v (want Alex station 1, then Cody station 2)", got)
	}
	if got := names(v.Assignments.Scramblers); !eq(got, []string{"Blake Bell"}) {
		t.Fatalf("scramblers = %v", got)
	}
	if got := names(v.Assignments.Runners); !eq(got, []string{"Blake Bell"}) {
		t.Fatalf("runners = %v", got)
	}
	// judges are dropped: Alex is a judge on 1002 but must not appear anywhere.
	for _, list := range [][]Assignee{v.Assignments.Scramblers, v.Assignments.Runners} {
		for _, a := range list {
			if a.Name == "Alex Ashby" {
				t.Fatalf("Alex (judge) leaked into staff lists")
			}
		}
	}

	// A group with no assignments -> nil.
	Advance(ctx, s, testCompID, 1, nil) // -> 333-r1-g3 (id 1003, only Cody's scrambler assignment)
	v, _ = RoomViewOf(ctx, s, testCompID, 1, 3)
	if v.Assignments == nil || len(v.Assignments.Scramblers) != 1 || v.Assignments.Scramblers[0].Name != "Cody Competitor" {
		t.Fatalf("group 1003 should have one scrambler (Cody): %+v", v.Assignments)
	}
	if len(v.Assignments.Competitors) != 0 {
		t.Fatalf("group 1003 has no competitors in the fixture: %+v", v.Assignments.Competitors)
	}

	// reconcile keeps assignments.
	if _, err := Reconcile(ctx, s, testCompID, loadFixture(t), ""); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	rows, _ := s.AssignmentsForActivity(ctx, testCompID, 1002)
	if len(rows) != 4 { // Alex+Cody competitor, Blake runner+scrambler
		t.Fatalf("after reconcile, activity 1002 has %d assignments, want 4", len(rows))
	}
}

func names(as []Assignee) []string {
	out := make([]string, len(as))
	for i, a := range as {
		out[i] = a.Name
	}
	return out
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func ptime(t *testing.T, s string) *time.Time {
	v := mustTime(t, s)
	return &v
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("bad time %q: %v", s, err)
	}
	return v.UTC()
}
