package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wcaannounce/internal/store"
	"wcaannounce/internal/wcif"
)

// testCompID matches fixtures/groups_demo.json's WCIF id -- every test that
// calls seeded(t) (which runs Seed on that fixture) must scope its store
// calls with this, since Seed derives the competition id from the WCIF
// itself rather than taking one as a parameter. Tests that build a fakeStore
// by hand (no fixture) reuse the same constant for simplicity.
const testCompID = "GroupsDemo2026"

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
	rooms, _ := s.ListRooms(ctx, testCompID)
	if len(rooms) != 2 {
		t.Fatalf("want 2 rooms, got %d", len(rooms))
	}
	comp, _ := s.GetCompetition(ctx, testCompID)
	if comp == nil || comp.ID != "GroupsDemo2026" {
		t.Fatalf("competition_id = %+v", comp)
	}
	// 333-r1 clusters across both stages -> one split sync group.
	id, ok, _ := s.SyncGroupID(ctx, testCompID, rooms[0].ID, "333-r1")
	if !ok {
		t.Fatal("expected 333-r1 sync group for stage A")
	}
	others, _ := s.OtherRoomsInSyncGroup(ctx, testCompID, id, rooms[0].ID)
	if len(others) != 1 {
		t.Fatalf("expected 1 sibling stage, got %d", len(others))
	}
}

func TestAdvanceFinishRevert(t *testing.T) {
	s := seeded(t)
	ctx := context.Background()
	rooms, _ := s.ListRooms(ctx, testCompID)
	a, b := rooms[0].ID, rooms[1].ID

	// B opens the round; A hasn't moved -> B waiting on A.
	rB, err := Advance(ctx, s, testCompID, b, nil)
	if err != nil {
		t.Fatalf("advance B: %v", err)
	}
	if rB.SiblingStatus.InSync {
		t.Fatalf("B should not be in sync yet: %+v", rB.SiblingStatus)
	}

	// A advances into a *different group* of the same round -> in sync.
	rA, err := Advance(ctx, s, testCompID, a, nil)
	if err != nil {
		t.Fatalf("advance A: %v", err)
	}
	if !rA.SiblingStatus.InSync {
		t.Fatalf("A and B on different groups of 333-r1 should read as in sync: %+v", rA.SiblingStatus)
	}

	// Drain A to the end, then finish it.
	for {
		if _, err := Advance(ctx, s, testCompID, a, nil); err != nil {
			break
		}
	}
	if _, err := Finish(ctx, s, testCompID, a, nil); err != nil {
		t.Fatalf("finish A: %v", err)
	}
	if cur, _ := s.CurrentActivity(ctx, testCompID, a); cur != nil {
		t.Fatalf("A should have no current after finish, got %v", cur.ActivityCode)
	}

	// Revert undoes the finish.
	rv, err := Revert(ctx, s, testCompID, a, nil)
	if err != nil {
		t.Fatalf("revert finish: %v", err)
	}
	if rv.ReopenedActivityID == nil {
		t.Fatalf("revert of finish should reopen an activity: %+v", rv)
	}
	if cur, _ := s.CurrentActivity(ctx, testCompID, a); cur == nil {
		t.Fatal("A should be current again after reverting finish")
	}

	// B is untouched the whole time.
	if cur, _ := s.CurrentActivity(ctx, testCompID, b); cur == nil || *cur.RoundCode != "333-r1" {
		t.Fatalf("B should still be on 333-r1, got %v", cur)
	}
}

func TestRevertOfAdvance(t *testing.T) {
	s := seeded(t)
	ctx := context.Background()
	rooms, _ := s.ListRooms(ctx, testCompID)
	a := rooms[0].ID

	first, _ := Advance(ctx, s, testCompID, a, nil)
	second, _ := Advance(ctx, s, testCompID, a, nil)
	rv, err := Revert(ctx, s, testCompID, a, nil)
	if err != nil {
		t.Fatalf("revert: %v", err)
	}
	if rv.RevertedActivityID == nil || *rv.RevertedActivityID != second.ActivityID {
		t.Fatalf("should revert the second advance, got %+v", rv)
	}
	cur, _ := s.CurrentActivity(ctx, testCompID, a)
	if cur == nil || cur.ID != first.ActivityID {
		t.Fatalf("current should be back to first activity, got %v", cur)
	}
	np, _ := s.NextPending(ctx, testCompID, a)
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
	if _, err := Advance(ctx, s, testCompID, a, &none); err != nil {
		t.Fatalf("first advance: %v", err)
	}
	// Device 2 still thinks there's no current -> rejected.
	if _, err := Advance(ctx, s, testCompID, a, &none); !errors.Is(err, ErrStaleView) {
		t.Fatalf("stale advance should be ErrStaleView, got %v", err)
	}
	// Device 1 (up to date) can continue.
	cur, _ := s.CurrentActivity(ctx, testCompID, a)
	if _, err := Advance(ctx, s, testCompID, a, &cur.ID); err != nil {
		t.Fatalf("fresh advance: %v", err)
	}
}

func TestReport(t *testing.T) {
	s := seeded(t)
	ctx := context.Background()
	rooms, _ := s.ListRooms(ctx, testCompID)

	for _, r := range rooms {
		for {
			if _, err := Advance(ctx, s, testCompID, r.ID, nil); err != nil {
				break
			}
		}
		if _, err := Finish(ctx, s, testCompID, r.ID, nil); err != nil {
			t.Fatalf("finish %d: %v", r.ID, err)
		}
	}

	rep, err := ScheduleReport(ctx, s, testCompID, time.Time{})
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
	csv, err := ReportCSV(ctx, s, testCompID, time.Time{})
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

// TestMultiTenantIsolation proves two competitions loaded at once -- even
// with COLLIDING WCIF room/activity ids -- stay fully isolated. This is the
// whole point of scoping every store call by competitionID.
func TestMultiTenantIsolation(t *testing.T) {
	s := newFakeStore()
	ctx := context.Background()
	const compA, compB = "CompA2026", "CompB2026"

	for _, compID := range []string{compA, compB} {
		if err := s.UpsertCompetition(ctx, store.Competition{ID: compID, Name: compID, Timezone: "UTC"}); err != nil {
			t.Fatal(err)
		}
		if err := s.InsertRoom(ctx, compID, store.Room{ID: 1, Name: "Stage A"}); err != nil {
			t.Fatal(err)
		}
		if err := s.InsertActivity(ctx, compID, store.Activity{
			ID: 1, RoomID: 1, ActivityCode: "333-r1", Name: "3x3x3 Round 1", IsRound: true,
			ScheduledStart: mustTime(t, "2026-01-10T10:00:00Z"), ScheduledEnd: mustTime(t, "2026-01-10T10:30:00Z"),
			Status: "pending",
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Advance ONLY compA's room 1 (id collides with compB's room 1).
	if _, err := Advance(ctx, s, compA, 1, nil); err != nil {
		t.Fatalf("advance compA: %v", err)
	}

	curA, _ := s.CurrentActivity(ctx, compA, 1)
	if curA == nil {
		t.Fatal("compA room 1 should have a current activity")
	}
	curB, _ := s.CurrentActivity(ctx, compB, 1)
	if curB != nil {
		t.Fatalf("compB room 1 (same numeric id) should be untouched, got %+v", curB)
	}

	// ListCompetitions sees both, correctly counted.
	comps, err := s.ListCompetitions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(comps) != 2 {
		t.Fatalf("want 2 competitions listed, got %d", len(comps))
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

// Out of sync = exactly one of the stages sharing a round has started it.
func TestSiblingSync(t *testing.T) {
	s := seeded(t)
	ctx := context.Background()
	rooms, _ := s.ListRooms(ctx, testCompID)
	a, b := rooms[0].ID, rooms[1].ID
	status := func(room int64) *SiblingStatus {
		ss, err := SiblingStatusOf(ctx, s, testCompID, room)
		if err != nil {
			t.Fatal(err)
		}
		return ss
	}

	// neither started 333-r1 yet -> no alarm on either side
	if !status(a).InSync || !status(b).InSync {
		t.Fatalf("idle stages before the round should read in sync: %+v / %+v", status(a), status(b))
	}

	// B starts it alone: B waits on A, A is told B started without it
	Advance(ctx, s, testCompID, b, nil)
	if got := status(b).WaitingOn; len(got) != 1 || got[0] != "Stage A" {
		t.Fatalf("B.waiting_on = %v, want [Stage A]", got)
	}
	if got := status(a).StartedWithoutUs; len(got) != 1 || got[0] != "Stage B" {
		t.Fatalf("A.started_without_us = %v, want [Stage B]", got)
	}

	// A catches up, runs through 333-r1 and moves on to 444-r1 while B is
	// still on 333-r1: B must NOT read as waiting on A (A already ran it)
	Advance(ctx, s, testCompID, a, nil) // 333-r1-g1
	Advance(ctx, s, testCompID, a, nil) // 333-r1-g3
	Advance(ctx, s, testCompID, a, nil) // 444-r1-g1
	if !status(b).InSync {
		t.Fatalf("B should be in sync once A has finished 333-r1: %+v", status(b))
	}
	if got := status(a).WaitingOn; len(got) != 1 || got[0] != "Stage B" {
		t.Fatalf("A started 444-r1 alone, waiting_on = %v, want [Stage B]", got)
	}
}
