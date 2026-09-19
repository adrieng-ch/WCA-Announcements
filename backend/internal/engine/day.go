package engine

import (
	"context"
	"errors"

	"wcaannounce/internal/store"
)

// Per-room "end of day" / "start of day" markers -- like Advance/Finish/
// Revert, this is a per-ROOM concept: each stage declares its own day over
// and reopened independently. It exists only so the operator log and report
// carry an explicit boundary, distinct from the day_number the report
// derives from scheduled dates, and never gates or affects a room's own
// Advance/Finish/Revert (no current-activity check, unlike those).

var (
	ErrDayAlreadyEnded = errors.New("this stage's day is already marked ended")
	ErrDayNotEnded     = errors.New("this stage's day is not currently marked ended")
)

type DayMarkResult struct {
	RoomID     int64  `json:"room_id"`
	Action     string `json:"action"`
	OccurredAt string `json:"occurred_at"`
}

func dayEnded(marks []store.DayMark) bool {
	if len(marks) == 0 {
		return false
	}
	return marks[len(marks)-1].Action == "day_end"
}

// RoomDayEnded reports whether the last thing anyone did on this room was
// end a day with no day_start since.
func RoomDayEnded(ctx context.Context, s store.Store, roomID int64) (bool, error) {
	marks, err := s.DayMarksForRoom(ctx, roomID)
	if err != nil {
		return false, err
	}
	return dayEnded(marks), nil
}

func MarkDayEnd(ctx context.Context, s store.Store, roomID int64) (*DayMarkResult, error) {
	return markDay(ctx, s, roomID, "day_end", true)
}

func MarkDayStart(ctx context.Context, s store.Store, roomID int64) (*DayMarkResult, error) {
	return markDay(ctx, s, roomID, "day_start", false)
}

func markDay(ctx context.Context, s store.Store, roomID int64, action string, wantEnded bool) (*DayMarkResult, error) {
	var res *DayMarkResult
	err := s.WithTx(ctx, func(tx store.Store) error {
		marks, err := tx.DayMarksForRoom(ctx, roomID)
		if err != nil {
			return err
		}
		if ended := dayEnded(marks); ended == wantEnded {
			if wantEnded {
				return ErrDayAlreadyEnded
			}
			return ErrDayNotEnded
		}
		t := now()
		if err := tx.AddDayMark(ctx, roomID, action, t); err != nil {
			return err
		}
		res = &DayMarkResult{RoomID: roomID, Action: action, OccurredAt: iso(t)}
		return nil
	})
	return res, err
}
