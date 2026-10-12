package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"wcaannounce/internal/store"
)

func TestDayMarksPerRoom(t *testing.T) {
	s := seeded(t)
	ctx := context.Background()
	rooms, _ := s.ListRooms(ctx, testCompID)
	roomA, roomB := rooms[0].ID, rooms[1].ID

	// starting a day that was never ended -> refused
	if _, err := MarkDayStart(ctx, s, testCompID, roomA); !errors.Is(err, ErrDayNotEnded) {
		t.Fatalf("want ErrDayNotEnded, got %v", err)
	}

	if _, err := MarkDayEnd(ctx, s, testCompID, roomA); err != nil {
		t.Fatalf("MarkDayEnd(A): %v", err)
	}
	endedA, _ := RoomDayEnded(ctx, s, testCompID, roomA)
	if !endedA {
		t.Fatal("room A should read as day-ended")
	}

	// the OTHER room is untouched -- per-stage, not competition-wide
	endedB, _ := RoomDayEnded(ctx, s, testCompID, roomB)
	if endedB {
		t.Fatal("room B should not be affected by room A's day_end")
	}

	// ending an already-ended day -> refused
	if _, err := MarkDayEnd(ctx, s, testCompID, roomA); !errors.Is(err, ErrDayAlreadyEnded) {
		t.Fatalf("want ErrDayAlreadyEnded, got %v", err)
	}

	if _, err := MarkDayStart(ctx, s, testCompID, roomA); err != nil {
		t.Fatalf("MarkDayStart(A): %v", err)
	}
	endedA, _ = RoomDayEnded(ctx, s, testCompID, roomA)
	if endedA {
		t.Fatal("room A should read as day-started again")
	}

	// both marks for room A show up in the report's merged operator log
	rep, err := ScheduleReport(ctx, s, testCompID, ptime(t, "2026-01-12T00:00:00Z").Add(0))
	if err != nil {
		t.Fatalf("ScheduleReport: %v", err)
	}
	var ends, starts int
	for _, e := range rep.OperatorLog {
		switch e.Action {
		case "day_end":
			ends++
		case "day_start":
			starts++
		}
	}
	if ends != 1 || starts != 1 {
		t.Fatalf("want 1 day_end + 1 day_start in the operator log, got %d/%d", ends, starts)
	}
}

func TestAdjustDayMark(t *testing.T) {
	s := seeded(t)
	ctx := context.Background()
	rooms, _ := s.ListRooms(ctx, testCompID)
	roomA := rooms[0].ID

	if _, err := AdjustDayMark(ctx, s, testCompID, roomA, ptime(t, "2026-01-10T18:00:00Z").UTC()); !errors.Is(err, ErrNoDayMarks) {
		t.Fatalf("want ErrNoDayMarks, got %v", err)
	}

	if _, err := MarkDayEnd(ctx, s, testCompID, roomA); err != nil {
		t.Fatalf("MarkDayEnd: %v", err)
	}
	corrected := ptime(t, "2026-01-10T18:32:00Z").UTC()
	res, err := AdjustDayMark(ctx, s, testCompID, roomA, corrected)
	if err != nil {
		t.Fatalf("AdjustDayMark: %v", err)
	}
	if res.Action != "day_end" {
		t.Fatalf("Action = %q, want day_end", res.Action)
	}

	view, err := RoomViewOf(ctx, s, testCompID, roomA, 3)
	if err != nil {
		t.Fatalf("RoomViewOf: %v", err)
	}
	if view.DayEndedAt == nil || *view.DayEndedAt != iso(corrected) {
		t.Fatalf("DayEndedAt = %v, want %s", view.DayEndedAt, iso(corrected))
	}
	// Must be a real (possibly empty) slice, not nil -- json.Marshal renders
	// a nil slice as `null`, which crashes frontend code expecting `[]`.
	if view.ConcurrentOthers == nil {
		t.Fatal("ConcurrentOthers is nil, want an empty slice (would serialize as JSON null)")
	}

	// the corrected time shows up in the report too, not just live state.
	rep, err := ScheduleReport(ctx, s, testCompID, time.Time{})
	if err != nil {
		t.Fatalf("ScheduleReport: %v", err)
	}
	found := false
	for _, e := range rep.OperatorLog {
		if e.Action == "day_end" && e.OccurredAtUTC == iso(corrected) {
			found = true
		}
	}
	if !found {
		t.Fatal("corrected day_end time not reflected in the report's operator log")
	}
}

// The real scenario the manual toggle couldn't express well: a room with a
// round today and another tomorrow. Finishing today's last round should
// auto-mark the day ended even though the room isn't "done" (more is
// pending), and Advancing into tomorrow's round should auto-clear it --
// without anyone touching MarkDayEnd/MarkDayStart directly.
func TestAutoDayBoundary(t *testing.T) {
	s := newFakeStore()
	ctx := context.Background()
	const roomID = int64(1)
	if err := s.UpsertCompetition(ctx, store.Competition{ID: testCompID, Name: testCompID, Timezone: "UTC"}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertRoom(ctx, testCompID, store.Room{ID: roomID, Name: "Stage A"}); err != nil {
		t.Fatal(err)
	}
	day1 := store.Activity{
		ID: 1, RoomID: roomID, ActivityCode: "333-r1", Name: "Day 1 Round", IsRound: true,
		ScheduledStart: mustTime(t, "2026-01-10T10:00:00Z"), ScheduledEnd: mustTime(t, "2026-01-10T10:30:00Z"),
		Status: "pending",
	}
	day2 := store.Activity{
		ID: 2, RoomID: roomID, ActivityCode: "444-r1", Name: "Day 2 Round", IsRound: true,
		ScheduledStart: mustTime(t, "2026-01-11T10:00:00Z"), ScheduledEnd: mustTime(t, "2026-01-11T10:30:00Z"),
		Status: "pending",
	}
	for _, a := range []store.Activity{day1, day2} {
		if err := s.InsertActivity(ctx, testCompID, a); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := Advance(ctx, s, testCompID, roomID, nil); err != nil {
		t.Fatalf("Advance into day 1: %v", err)
	}
	if ended, _ := RoomDayEnded(ctx, s, testCompID, roomID); ended {
		t.Fatal("should not be day-ended while day 1's round is still current")
	}

	if _, err := Finish(ctx, s, testCompID, roomID, nil); err != nil {
		t.Fatalf("Finish day 1: %v", err)
	}
	ended, err := RoomDayEnded(ctx, s, testCompID, roomID)
	if err != nil {
		t.Fatal(err)
	}
	if !ended {
		t.Fatal("finishing the last round of the day should auto-mark it ended, even with day 2 still pending")
	}

	view, err := RoomViewOf(ctx, s, testCompID, roomID, 3)
	if err != nil {
		t.Fatalf("RoomViewOf: %v", err)
	}
	if !view.DayEnded || view.EndedDayNumber != 1 {
		t.Fatalf("view = day_ended=%v ended_day_number=%d, want true/1", view.DayEnded, view.EndedDayNumber)
	}
	if len(view.NextUp) != 1 || view.NextUp[0].Name != "Day 2 Round" {
		t.Fatalf("next up should still show day 2's round: %+v", view.NextUp)
	}
	if !view.CanRevert {
		t.Fatal("finishing the day should be undoable")
	}

	// undoing the day-closing Finish also undoes its day_end, then redo it
	if _, err := Revert(ctx, s, testCompID, roomID, nil); err != nil {
		t.Fatalf("Revert finish: %v", err)
	}
	if ended, _ := RoomDayEnded(ctx, s, testCompID, roomID); ended {
		t.Fatal("reverting the day-closing Finish should un-end the day")
	}
	if cur, _ := s.CurrentActivity(ctx, testCompID, roomID); cur == nil || cur.ID != 1 {
		t.Fatalf("day 1's round should be current again, got %+v", cur)
	}
	if _, err := Finish(ctx, s, testCompID, roomID, nil); err != nil {
		t.Fatalf("re-Finish day 1: %v", err)
	}

	if _, err := Advance(ctx, s, testCompID, roomID, nil); err != nil {
		t.Fatalf("Advance into day 2: %v", err)
	}
	if ended, _ := RoomDayEnded(ctx, s, testCompID, roomID); ended {
		t.Fatal("advancing into day 2 should auto-clear the day-ended mark")
	}
}
