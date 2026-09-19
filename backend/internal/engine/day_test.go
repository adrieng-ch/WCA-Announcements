package engine

import (
	"context"
	"errors"
	"testing"

	"wcaannounce/internal/store"
)

func TestDayMarksPerRoom(t *testing.T) {
	s := seeded(t)
	ctx := context.Background()
	rooms, _ := s.ListRooms(ctx)
	roomA, roomB := rooms[0].ID, rooms[1].ID

	// starting a day that was never ended -> refused
	if _, err := MarkDayStart(ctx, s, roomA); !errors.Is(err, ErrDayNotEnded) {
		t.Fatalf("want ErrDayNotEnded, got %v", err)
	}

	if _, err := MarkDayEnd(ctx, s, roomA); err != nil {
		t.Fatalf("MarkDayEnd(A): %v", err)
	}
	endedA, _ := RoomDayEnded(ctx, s, roomA)
	if !endedA {
		t.Fatal("room A should read as day-ended")
	}

	// the OTHER room is untouched -- per-stage, not competition-wide
	endedB, _ := RoomDayEnded(ctx, s, roomB)
	if endedB {
		t.Fatal("room B should not be affected by room A's day_end")
	}

	// ending an already-ended day -> refused
	if _, err := MarkDayEnd(ctx, s, roomA); !errors.Is(err, ErrDayAlreadyEnded) {
		t.Fatalf("want ErrDayAlreadyEnded, got %v", err)
	}

	if _, err := MarkDayStart(ctx, s, roomA); err != nil {
		t.Fatalf("MarkDayStart(A): %v", err)
	}
	endedA, _ = RoomDayEnded(ctx, s, roomA)
	if endedA {
		t.Fatal("room A should read as day-started again")
	}

	// both marks for room A show up in the report's merged operator log
	rep, err := ScheduleReport(ctx, s, ptime(t, "2026-01-12T00:00:00Z").Add(0))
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

// The real scenario the manual toggle couldn't express well: a room with a
// round today and another tomorrow. Finishing today's last round should
// auto-mark the day ended even though the room isn't "done" (more is
// pending), and Advancing into tomorrow's round should auto-clear it --
// without anyone touching MarkDayEnd/MarkDayStart directly.
func TestAutoDayBoundary(t *testing.T) {
	s := newFakeStore()
	ctx := context.Background()
	const roomID = int64(1)
	if err := s.InsertRoom(ctx, store.Room{ID: roomID, Name: "Stage A"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMeta(ctx, "timezone", "UTC"); err != nil {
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
		if err := s.InsertActivity(ctx, a); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := Advance(ctx, s, roomID, nil); err != nil {
		t.Fatalf("Advance into day 1: %v", err)
	}
	if ended, _ := RoomDayEnded(ctx, s, roomID); ended {
		t.Fatal("should not be day-ended while day 1's round is still current")
	}

	if _, err := Finish(ctx, s, roomID, nil); err != nil {
		t.Fatalf("Finish day 1: %v", err)
	}
	ended, err := RoomDayEnded(ctx, s, roomID)
	if err != nil {
		t.Fatal(err)
	}
	if !ended {
		t.Fatal("finishing the last round of the day should auto-mark it ended, even with day 2 still pending")
	}

	view, err := RoomViewOf(ctx, s, roomID, 3)
	if err != nil {
		t.Fatalf("RoomViewOf: %v", err)
	}
	if !view.DayEnded || view.EndedDayNumber != 1 {
		t.Fatalf("view = day_ended=%v ended_day_number=%d, want true/1", view.DayEnded, view.EndedDayNumber)
	}
	if len(view.NextUp) != 1 || view.NextUp[0].Name != "Day 2 Round" {
		t.Fatalf("next up should still show day 2's round: %+v", view.NextUp)
	}

	if _, err := Advance(ctx, s, roomID, nil); err != nil {
		t.Fatalf("Advance into day 2: %v", err)
	}
	if ended, _ := RoomDayEnded(ctx, s, roomID); ended {
		t.Fatal("advancing into day 2 should auto-clear the day-ended mark")
	}
}
