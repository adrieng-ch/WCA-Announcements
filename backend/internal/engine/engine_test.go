package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wcaannounce/internal/wcif"
)

func loadFixture(t *testing.T) *wcif.Ingested {
	t.Helper()
	p := filepath.Join("..", "..", "fixtures", "groups_demo.json")
	f, err := os.Open(p)
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	defer f.Close()
	ing, err := wcif.Load(f)
	if err != nil {
		t.Fatalf("load fixture: %v", err)
	}
	return ing
}

func seeded(t *testing.T) *fakeStore {
	t.Helper()
	s := newFakeStore()
	if err := Seed(context.Background(), s, loadFixture(t), ""); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return s
}

func TestSeedShape(t *testing.T) {
	s := seeded(t)
	ctx := context.Background()
	rooms, _ := s.ListRooms(ctx)
	if len(rooms) != 2 {
		t.Fatalf("want 2 rooms, got %d", len(rooms))
	}
	meta, _ := s.Meta(ctx)
	if meta["competition_id"] != "GroupsDemo2026" {
		t.Fatalf("competition_id = %q", meta["competition_id"])
	}
	// 333-r1 clusters across both stages -> one split sync group.
	id, ok, _ := s.SyncGroupID(ctx, rooms[0].ID, "333-r1")
	if !ok {
		t.Fatal("expected 333-r1 sync group for stage A")
	}
	others, _ := s.OtherRoomsInSyncGroup(ctx, id, rooms[0].ID)
	if len(others) != 1 {
		t.Fatalf("expected 1 sibling stage, got %d", len(others))
	}
}

func TestAdvanceFinishRevert(t *testing.T) {
	s := seeded(t)
	ctx := context.Background()
	rooms, _ := s.ListRooms(ctx)
	a, b := rooms[0].ID, rooms[1].ID

	// B opens the round; A hasn't moved -> B waiting on A.
	rB, err := Advance(ctx, s, b, nil)
	if err != nil {
		t.Fatalf("advance B: %v", err)
	}
	if rB.SiblingStatus.InSync {
		t.Fatalf("B should not be in sync yet: %+v", rB.SiblingStatus)
	}

	// A advances into a *different group* of the same round -> in sync.
	rA, err := Advance(ctx, s, a, nil)
	if err != nil {
		t.Fatalf("advance A: %v", err)
	}
	if !rA.SiblingStatus.InSync {
		t.Fatalf("A and B on different groups of 333-r1 should read as in sync: %+v", rA.SiblingStatus)
	}

	// Drain A to the end, then finish it.
	for {
		if _, err := Advance(ctx, s, a, nil); err != nil {
			break
		}
	}
	if _, err := Finish(ctx, s, a, nil); err != nil {
		t.Fatalf("finish A: %v", err)
	}
	if cur, _ := s.CurrentActivity(ctx, a); cur != nil {
		t.Fatalf("A should have no current after finish, got %v", cur.ActivityCode)
	}

	// Revert undoes the finish.
	rv, err := Revert(ctx, s, a, nil)
	if err != nil {
		t.Fatalf("revert finish: %v", err)
	}
	if rv.ReopenedActivityID == nil {
		t.Fatalf("revert of finish should reopen an activity: %+v", rv)
	}
	if cur, _ := s.CurrentActivity(ctx, a); cur == nil {
		t.Fatal("A should be current again after reverting finish")
	}

	// B is untouched the whole time.
	if cur, _ := s.CurrentActivity(ctx, b); cur == nil || *cur.RoundCode != "333-r1" {
		t.Fatalf("B should still be on 333-r1, got %v", cur)
	}
}

func TestRevertOfAdvance(t *testing.T) {
	s := seeded(t)
	ctx := context.Background()
	rooms, _ := s.ListRooms(ctx)
	a := rooms[0].ID

	first, _ := Advance(ctx, s, a, nil)
	second, _ := Advance(ctx, s, a, nil)
	rv, err := Revert(ctx, s, a, nil)
	if err != nil {
		t.Fatalf("revert: %v", err)
	}
	if rv.RevertedActivityID == nil || *rv.RevertedActivityID != second.ActivityID {
		t.Fatalf("should revert the second advance, got %+v", rv)
	}
	cur, _ := s.CurrentActivity(ctx, a)
	if cur == nil || cur.ID != first.ActivityID {
		t.Fatalf("current should be back to first activity, got %v", cur)
	}
	np, _ := s.NextPending(ctx, a)
	if np == nil || np.ID != second.ActivityID {
		t.Fatalf("second activity should be pending again, got %v", np)
	}
}

func TestStaleView(t *testing.T) {
	s := seeded(t)
	ctx := context.Background()
	a := int64(1)

	// Device 1 sees "no current" and advances.
	none := int64(0)
	if _, err := Advance(ctx, s, a, &none); err != nil {
		t.Fatalf("first advance: %v", err)
	}
	// Device 2 still thinks there's no current -> rejected.
	if _, err := Advance(ctx, s, a, &none); !errors.Is(err, ErrStaleView) {
		t.Fatalf("stale advance should be ErrStaleView, got %v", err)
	}
	// Device 1 (up to date) can continue.
	cur, _ := s.CurrentActivity(ctx, a)
	if _, err := Advance(ctx, s, a, &cur.ID); err != nil {
		t.Fatalf("fresh advance: %v", err)
	}
}

func TestReport(t *testing.T) {
	s := seeded(t)
	ctx := context.Background()
	rooms, _ := s.ListRooms(ctx)

	for _, r := range rooms {
		for {
			if _, err := Advance(ctx, s, r.ID, nil); err != nil {
				break
			}
		}
		if _, err := Finish(ctx, s, r.ID, nil); err != nil {
			t.Fatalf("finish %d: %v", r.ID, err)
		}
	}

	rep, err := ScheduleReport(ctx, s, time.Time{})
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	if !rep.Complete {
		t.Fatalf("report should be complete after finishing every stage")
	}
	if rep.Overall.Activities != 8 || rep.Overall.Ran != 8 {
		t.Fatalf("overall = %+v", rep.Overall)
	}
	// Every activity finished, so planned/actual END time + delta should all
	// be populated, not just the start side.
	for _, a := range rep.Activities {
		if a.ScheduledEndHM == "" {
			t.Fatalf("activity %d missing ScheduledEndHM", a.ActivityID)
		}
		if a.ActualEndHM == nil || a.EndDeltaMin == nil {
			t.Fatalf("activity %d missing actual end time/delta: %+v", a.ActivityID, a)
		}
	}
	if len(rep.Rooms) != 2 {
		t.Fatalf("want 2 room summaries, got %d", len(rep.Rooms))
	}
	csv, err := ReportCSV(ctx, s, time.Time{})
	if err != nil {
		t.Fatalf("csv: %v", err)
	}
	if n := countLines(csv); n != 9 { // header + 8
		t.Fatalf("csv line count = %d\n%s", n, csv)
	}
	// Finishing the very last round of a room's day auto-marks day_end (see
	// day.go), so the tail is that day_end, immediately after its "finish".
	n := len(rep.OperatorLog)
	if n < 2 || rep.OperatorLog[n-1].Action != "day_end" || rep.OperatorLog[n-2].Action != "finish" {
		t.Fatalf("operator log tail = %+v", rep.OperatorLog)
	}
}

func countLines(s string) int {
	n := 0
	for _, r := range s {
		if r == '\n' {
			n++
		}
	}
	return n
}
