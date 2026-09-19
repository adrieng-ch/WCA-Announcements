package engine

import (
	"context"
	"testing"
	"time"

	"wcaannounce/internal/store"
)

// A room with a real round, a logistics block ("Lunch"), and another real
// round: is_round=false must never occupy the pointer (Advance skips
// straight from round to round), but it should still surface as NextOther
// while it's the next thing up, shifted by however late/early the room is
// actually running.
func newRoomWithLunch(t *testing.T) (*fakeStore, int64, int64, int64, int64) {
	t.Helper()
	s := newFakeStore()
	ctx := context.Background()
	const roomID = int64(1)
	if err := s.UpsertCompetition(ctx, store.Competition{ID: testCompID, Name: testCompID, Timezone: "UTC"}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertRoom(ctx, testCompID, store.Room{ID: roomID, Name: "Stage A"}); err != nil {
		t.Fatal(err)
	}
	roundA := store.Activity{
		ID: 1, RoomID: roomID, ActivityCode: "333-r1", Name: "3x3x3 Round 1", IsRound: true,
		ScheduledStart: ptime(t, "2026-01-10T10:00:00Z").UTC(), ScheduledEnd: ptime(t, "2026-01-10T10:30:00Z").UTC(),
		Status: "pending",
	}
	lunch := store.Activity{
		ID: 2, RoomID: roomID, ActivityCode: "other-lunch", Name: "Lunch", IsRound: false,
		ScheduledStart: ptime(t, "2026-01-10T10:30:00Z").UTC(), ScheduledEnd: ptime(t, "2026-01-10T11:00:00Z").UTC(),
		Status: "pending",
	}
	roundB := store.Activity{
		ID: 3, RoomID: roomID, ActivityCode: "444-r1", Name: "4x4x4 Round 1", IsRound: true,
		ScheduledStart: ptime(t, "2026-01-10T11:00:00Z").UTC(), ScheduledEnd: ptime(t, "2026-01-10T11:30:00Z").UTC(),
		Status: "pending",
	}
	for _, a := range []store.Activity{roundA, lunch, roundB} {
		if err := s.InsertActivity(ctx, testCompID, a); err != nil {
			t.Fatal(err)
		}
	}
	return s, roomID, roundA.ID, lunch.ID, roundB.ID
}

func TestOtherActivityNeverBlocks(t *testing.T) {
	s, roomID, roundAID, _, roundBID := newRoomWithLunch(t)
	ctx := context.Background()

	// Not counted until it's a round: 2 rounds pending, not 3 activities.
	_, pending, err := s.Counts(ctx, testCompID, roomID)
	if err != nil {
		t.Fatal(err)
	}
	if pending != 2 {
		t.Fatalf("want 2 pending rounds (lunch excluded), got %d", pending)
	}

	adv, err := Advance(ctx, s, testCompID, roomID, nil)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if adv.ActivityID != roundAID {
		t.Fatalf("Advance should land on round A, got %d", adv.ActivityID)
	}

	// Late start: round A actually began 30 minutes after its scheduled time.
	late := ptime(t, "2026-01-10T10:30:00Z")
	if _, err := AdjustTimes(ctx, s, testCompID, roundAID, late, nil); err != nil {
		t.Fatalf("AdjustTimes: %v", err)
	}

	view, err := RoomViewOf(ctx, s, testCompID, roomID, 3)
	if err != nil {
		t.Fatalf("RoomViewOf: %v", err)
	}
	if view.NextOther == nil {
		t.Fatal("want NextOther populated with Lunch while round A is current")
	}
	if view.NextOther.Name != "Lunch" {
		t.Fatalf("NextOther = %q, want Lunch", view.NextOther.Name)
	}
	if view.NextOther.DriftMin != 30 {
		t.Fatalf("DriftMin = %v, want 30 (round A started 30min late)", view.NextOther.DriftMin)
	}
	wantExpected := "2026-01-10T11:00:00Z" // lunch's 10:30 scheduled start + 30min drift
	if got := view.NextOther.ExpectedStart; got[:len(wantExpected)] != wantExpected {
		t.Fatalf("ExpectedStart = %q, want to start with %q", got, wantExpected)
	}

	// Advancing skips straight from round A to round B -- lunch is never current.
	if _, err := Finish(ctx, s, testCompID, roomID, nil); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	adv2, err := Advance(ctx, s, testCompID, roomID, nil)
	if err != nil {
		t.Fatalf("Advance past lunch: %v", err)
	}
	if adv2.ActivityID != roundBID {
		t.Fatalf("Advance should skip lunch straight to round B, got %d", adv2.ActivityID)
	}

	// Once round B is current, lunch is behind us -- no longer "next".
	view2, err := RoomViewOf(ctx, s, testCompID, roomID, 3)
	if err != nil {
		t.Fatalf("RoomViewOf: %v", err)
	}
	if view2.NextOther != nil {
		t.Fatalf("want no NextOther once round B is current, got %+v", *view2.NextOther)
	}

	// lunch itself never ran and never counts against completion.
	rep, err := ScheduleReport(ctx, s, testCompID, time.Time{})
	if err != nil {
		t.Fatalf("ScheduleReport: %v", err)
	}
	if rep.Overall.NotRun != 0 {
		t.Fatalf("lunch should not count as not-run, got NotRun=%d", rep.Overall.NotRun)
	}
}

// Real WCIF room schedules interleave multiple event tracks: a logistics
// block can be scheduled to START while an unrelated round is still
// running (prep for a LATER round, not a break after the current one).
// NextOther must not surface it just because it falls chronologically
// between the current round's start and the next round's start -- only a
// block that starts at or after the CURRENT round's END counts.
func TestNextOtherIgnoresParallelTrackOverlap(t *testing.T) {
	s := newFakeStore()
	ctx := context.Background()
	const roomID = int64(1)
	if err := s.UpsertCompetition(ctx, store.Competition{ID: testCompID, Name: testCompID, Timezone: "UTC"}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertRoom(ctx, testCompID, store.Room{ID: roomID, Name: "Salle du rez"}); err != nil {
		t.Fatal(err)
	}
	groupB := store.Activity{ // e.g. "5x5x5 Cube, Round 1, Group 2"
		ID: 1, RoomID: roomID, ActivityCode: "555-r1-g2", Name: "5x5x5 Round 1 Group 2", IsRound: true,
		ScheduledStart: mustTime(t, "2026-09-19T08:45:00Z"), ScheduledEnd: mustTime(t, "2026-09-19T09:15:00Z"),
		Status: "pending",
	}
	// Overlaps groupB (starts before it ends) AND bleeds into blindfoldedR1
	// below -- prep for the Multi-Blind round later in the day, unrelated to
	// either neighbor.
	cubeSubmission := store.Activity{
		ID: 2, RoomID: roomID, ActivityCode: "other-multi", Name: "Cube submission for 3x3x3 Multi-Blind", IsRound: false,
		ScheduledStart: mustTime(t, "2026-09-19T08:55:00Z"), ScheduledEnd: mustTime(t, "2026-09-19T09:40:00Z"),
		Status: "pending",
	}
	blindfoldedR1 := store.Activity{
		ID: 3, RoomID: roomID, ActivityCode: "555bf-r1-g1", Name: "5x5x5 Blindfolded Round 1", IsRound: true,
		ScheduledStart: mustTime(t, "2026-09-19T09:15:00Z"), ScheduledEnd: mustTime(t, "2026-09-19T10:30:00Z"),
		Status: "pending",
	}
	for _, a := range []store.Activity{groupB, cubeSubmission, blindfoldedR1} {
		if err := s.InsertActivity(ctx, testCompID, a); err != nil {
			t.Fatal(err)
		}
	}

	adv, err := Advance(ctx, s, testCompID, roomID, nil)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if adv.ActivityID != groupB.ID {
		t.Fatalf("want groupB current, got %d", adv.ActivityID)
	}

	view, err := RoomViewOf(ctx, s, testCompID, roomID, 3)
	if err != nil {
		t.Fatalf("RoomViewOf: %v", err)
	}
	if view.NextOther != nil {
		t.Fatalf("cube submission overlaps the current round -- should not surface as NextOther, got %+v", *view.NextOther)
	}
	// It's not a "next" gap, but it's still relevant right now -- must show
	// up as a concurrent activity instead of vanishing entirely.
	if len(view.ConcurrentOthers) != 1 || view.ConcurrentOthers[0].Name != cubeSubmission.Name {
		t.Fatalf("want cube submission listed as a concurrent activity, got %+v", view.ConcurrentOthers)
	}
}

// A logistics block scheduled on a NEW day shouldn't inherit the previous
// day's lateness -- a fresh day starts on schedule until proven otherwise.
func TestNextOtherDriftResetsAcrossDayBoundary(t *testing.T) {
	s := newFakeStore()
	ctx := context.Background()
	const roomID = int64(1)
	if err := s.UpsertCompetition(ctx, store.Competition{ID: testCompID, Name: testCompID, Timezone: "UTC"}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertRoom(ctx, testCompID, store.Room{ID: roomID, Name: "Stage A"}); err != nil {
		t.Fatal(err)
	}
	day1Round := store.Activity{
		ID: 1, RoomID: roomID, ActivityCode: "333-r1", Name: "Day 1 Round", IsRound: true,
		ScheduledStart: mustTime(t, "2026-01-10T10:00:00Z"), ScheduledEnd: mustTime(t, "2026-01-10T10:30:00Z"),
		Status: "pending",
	}
	day2Checkin := store.Activity{
		ID: 2, RoomID: roomID, ActivityCode: "other-checkin", Name: "Day 2 Checkin", IsRound: false,
		ScheduledStart: mustTime(t, "2026-01-11T08:00:00Z"), ScheduledEnd: mustTime(t, "2026-01-11T08:30:00Z"),
		Status: "pending",
	}
	day2Round := store.Activity{
		ID: 3, RoomID: roomID, ActivityCode: "444-r1", Name: "Day 2 Round", IsRound: true,
		ScheduledStart: mustTime(t, "2026-01-11T09:00:00Z"), ScheduledEnd: mustTime(t, "2026-01-11T09:30:00Z"),
		Status: "pending",
	}
	for _, a := range []store.Activity{day1Round, day2Checkin, day2Round} {
		if err := s.InsertActivity(ctx, testCompID, a); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := Advance(ctx, s, testCompID, roomID, nil); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	// Day 1's round finished 45 minutes late.
	if _, err := Finish(ctx, s, testCompID, roomID, nil); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	if _, err := AdjustTimes(ctx, s, testCompID, day1Round.ID,
		ptime(t, "2026-01-10T10:00:00Z"), ptime(t, "2026-01-10T11:15:00Z")); err != nil {
		t.Fatalf("AdjustTimes: %v", err)
	}

	view, err := RoomViewOf(ctx, s, testCompID, roomID, 3)
	if err != nil {
		t.Fatalf("RoomViewOf: %v", err)
	}
	if view.NextOther == nil {
		t.Fatal("want NextOther populated with day 2's checkin")
	}
	if view.NextOther.DriftMin != 0 {
		t.Fatalf("DriftMin = %v, want 0 -- day 2 shouldn't inherit day 1's 45min lateness", view.NextOther.DriftMin)
	}
	if view.NextOther.ExpectedStart != view.NextOther.ScheduledStart {
		t.Fatalf("ExpectedStart (%s) should equal ScheduledStart (%s) with 0 drift",
			view.NextOther.ExpectedStart, view.NextOther.ScheduledStart)
	}
}
