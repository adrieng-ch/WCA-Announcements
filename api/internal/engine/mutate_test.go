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

	first, _ := Advance(ctx, s, a, nil) // -> current, actual_start = now

	// pending activity -> refused
	np, _ := s.NextPending(ctx, a)
	if _, err := AdjustTimes(ctx, s, np.ID, ptime(t, "2026-01-10T08:31:00Z"), nil); !errors.Is(err, ErrCannotAdjust) {
		t.Fatalf("adjusting a pending activity should fail: %v", err)
	}

	// missing activity -> 404-ish
	if _, err := AdjustTimes(ctx, s, 999999, ptime(t, "2026-01-10T08:00:00Z"), nil); !errors.Is(err, ErrActivityNotFound) {
		t.Fatalf("want ErrActivityNotFound, got %v", err)
	}

	// current activity: correct the start
	want := ptime(t, "2026-01-10T08:02:00Z")
	if _, err := AdjustTimes(ctx, s, first.ActivityID, want, nil); err != nil {
		t.Fatalf("adjust current: %v", err)
	}
	got, _ := s.ActivityByID(ctx, first.ActivityID)
	if got.ActualStart == nil || !got.ActualStart.Equal(*want) {
		t.Fatalf("actual_start = %v, want %v", got.ActualStart, want)
	}

	// end before start on a finished activity -> refused
	Advance(ctx, s, a, nil) // first is now done
	if _, err := AdjustTimes(ctx, s, first.ActivityID,
		ptime(t, "2026-01-10T09:00:00Z"), ptime(t, "2026-01-10T08:00:00Z")); !errors.Is(err, ErrCannotAdjust) {
		t.Fatalf("end<start should fail: %v", err)
	}

	// the adjust actions are in the operator log
	rep, _ := ScheduleReport(ctx, s, time.Time{})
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

func TestReconcile(t *testing.T) {
	s := seeded(t)
	ctx := context.Background()
	a := int64(1)

	Advance(ctx, s, a, nil) // 333-r1-g1 -> done ... wait, current
	Advance(ctx, s, a, nil) // g1 done, 333-r1-g3 (id 1003) current

	if cur, _ := s.CurrentActivity(ctx, a); cur == nil || cur.ID != 1003 {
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

	res, err := Reconcile(ctx, s, ing, "")
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if res.Removed != 1 || res.Orphaned != 1 || res.Added != 1 {
		t.Fatalf("res = %+v (want removed 1, orphaned 1, added 1)", res)
	}

	// The running round was orphaned but is still current.
	if cur, _ := s.CurrentActivity(ctx, a); cur == nil || cur.ID != 1003 {
		t.Fatalf("orphaned round should still be current, got %v", cur)
	}
	// New group is now the next pending on Stage A.
	if np, _ := s.NextPending(ctx, a); np == nil || np.ID != 9001 {
		t.Fatalf("next pending should be the new 9001, got %v", np)
	}
	// The deleted pending activity is gone.
	if got, _ := s.ActivityByID(ctx, 1012); got != nil {
		t.Fatalf("1012 should have been deleted")
	}
	// Counts exclude the orphaned round; done=1 (g1), pending = 9001 + 444-r1-g1.
	done, pending, _ := s.Counts(ctx, a)
	if done != 1 || pending != 2 {
		t.Fatalf("counts = %d done / %d pending, want 1 / 2", done, pending)
	}
	// The orphaned round is still in the report (it ran).
	rep, _ := ScheduleReport(ctx, s, time.Time{})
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
	if _, err := Reconcile(ctx, s, other, ""); !errors.Is(err, ErrDifferentCompetition) {
		t.Fatalf("want ErrDifferentCompetition, got %v", err)
	}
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
