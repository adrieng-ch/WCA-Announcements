package engine

import (
	"context"
	"errors"
	"testing"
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
