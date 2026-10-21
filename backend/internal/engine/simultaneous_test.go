package engine

import (
	"context"
	"testing"
	"time"
)

// Blue started every group of the split round 6 min after Red: flagged in
// the cleanup (review-only, one batch per parallel slot) and listed in the
// report for the delegate report.
func TestNonSimultaneousStarts(t *testing.T) {
	ctx := context.Background()
	s := splitRound(t, 20*time.Minute, 20*time.Minute, 6*time.Minute)

	got := suggestionsByID(t, s, testCompID)
	checkSuggestions(t, got, map[int64]wantSg{
		101: {"desync", "", "", ""}, 102: {"desync", "", "", ""},
		103: {"desync", "", "", ""}, 104: {"desync", "", "", ""},
	}, nil)
	if got[101].Batch == "" || got[101].Batch != got[102].Batch || got[101].Batch == got[103].Batch {
		t.Fatalf("each parallel slot is its own batch: %q %q %q", got[101].Batch, got[102].Batch, got[103].Batch)
	}

	rep, err := ScheduleReport(ctx, s, testCompID, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.NonSimultaneousStarts) != 3 {
		t.Fatalf("want 3 slots in the report, got %+v", rep.NonSimultaneousStarts)
	}
	first := rep.NonSimultaneousStarts[0]
	if first.SpreadMin != 6 || len(first.Stages) != 2 || first.Stages[0].Room != "Red" || first.Stages[1].AfterFirstMin != 6 {
		t.Fatalf("slot detail wrong: %+v", first)
	}

	// a note explains it in the report; resolving one member clears the slot
	// from the cleanup but not from the report (it still happened)
	SetNote(ctx, s, testCompID, 102, "Blue's scramblers were late", "x")
	if err := ResolveCleanup(ctx, s, testCompID, 101); err != nil {
		t.Fatal(err)
	}
	got = suggestionsByID(t, s, testCompID)
	if _, ok := got[102]; ok {
		t.Fatalf("resolving one member resolves the whole slot")
	}
	rep, _ = ScheduleReport(ctx, s, testCompID, time.Time{})
	if n := rep.NonSimultaneousStarts[0].Stages[1].Note; n != "Blue's scramblers were late" {
		t.Fatalf("the note should show in the report, got %q", n)
	}

	// a late click corrected with adjust: aligned, so no longer flagged
	if _, err := AdjustTimes(ctx, s, testCompID, 104, ptime(t, "2026-01-10T10:20:00Z"), ptime(t, "2026-01-10T10:46:00Z")); err != nil {
		t.Fatal(err)
	}
	rep, _ = ScheduleReport(ctx, s, testCompID, time.Time{})
	for _, ns := range rep.NonSimultaneousStarts {
		for _, st := range ns.Stages {
			if st.ActivityID == 104 {
				t.Fatalf("an aligned slot must drop off the report: %+v", ns)
			}
		}
	}

	// within the threshold: ordinary click jitter, nothing flagged
	rep, _ = ScheduleReport(ctx, splitRound(t, 20*time.Minute, 20*time.Minute, 2*time.Minute), testCompID, time.Time{})
	if len(rep.NonSimultaneousStarts) != 0 {
		t.Fatalf("2 min apart is jitter, got %+v", rep.NonSimultaneousStarts)
	}
}

// Live: Red started G3 of the split round; Blue, about to start G4, sees it.
func TestParallelStartedLive(t *testing.T) {
	ctx := context.Background()
	s := snSeeded(t)
	const red, blue = int64(1), int64(2)
	if _, err := Advance(ctx, s, snID, red, nil); err != nil {
		t.Fatal(err)
	}
	rv, _ := RoomViewOf(ctx, s, snID, blue, 2)
	if rv.ParallelStarted == nil || len(rv.ParallelStarted.Rooms) != 1 || rv.ParallelStarted.Rooms[0] != "Red Stage" {
		t.Fatalf("Blue should see Red already started its parallel group, got %+v", rv.ParallelStarted)
	}
	if rv, _ = RoomViewOf(ctx, s, snID, red, 2); rv.ParallelStarted != nil {
		t.Fatalf("Red's next group hasn't started anywhere, got %+v", rv.ParallelStarted)
	}
	Advance(ctx, s, snID, blue, nil)
	if rv, _ = RoomViewOf(ctx, s, snID, blue, 2); rv.ParallelStarted != nil {
		t.Fatalf("Blue started the slot itself (its next group shares it): no warning, got %+v", rv.ParallelStarted)
	}
}

// The fixture schedules two groups per stage at 07:15 (G1+G2 on Red and on
// Blue). Red and Blue start the slot together, then each runs its second
// 07:15 group 20 min later: that's the same stage carrying on, not a
// non-simultaneous start.
func TestDesyncSameStageGroupsInOneSlot(t *testing.T) {
	ctx := context.Background()
	s := snSeeded(t)
	for _, room := range []int64{1, 2} {
		Advance(ctx, s, snID, room, nil)
	}
	orig := now
	now = func() time.Time { return orig().Add(20 * time.Minute) }
	defer func() { now = orig }()
	for _, room := range []int64{1, 2} {
		Advance(ctx, s, snID, room, nil)
	}
	all, _ := s.AllActivities(ctx, snID)
	if got := desyncSlots(all); len(got) != 0 {
		t.Fatalf("same-stage groups in one slot aren't a desync: %+v", got)
	}
}
