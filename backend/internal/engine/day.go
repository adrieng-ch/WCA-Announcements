package engine

import (
	"context"
	"errors"
	"time"

	"wcaannounce/internal/store"
)

// Per-room "end of day" / "start of day" markers -- like Advance/Finish/
// Revert, this is a per-ROOM concept: each stage declares its own day over
// and reopened independently. It exists only so the operator log and report
// carry an explicit boundary, distinct from the day_number the report
// derives from scheduled dates, and never gates or affects a room's own
// Advance/Finish/Revert.
//
// Fully automatic, fired as a side effect of the normal Finish/Advance
// clicks -- there is no separate "end day" button. Finish marks day_end the
// moment there's nothing else scheduled for THAT calendar day (venue-local);
// Advance clears it the moment the room picks back up. MarkDayEnd/
// MarkDayStart below remain as a manual escape hatch (e.g. correcting a
// schedule that doesn't reflect what actually happened) but the UI no longer
// exposes them as their own controls.

var (
	ErrDayAlreadyEnded = errors.New("this stage's day is already marked ended")
	ErrDayNotEnded     = errors.New("this stage's day is not currently marked ended")
	ErrNoDayMarks      = errors.New("this stage has no end/start-of-day mark yet")
)

func loadLoc(tz string) *time.Location {
	loc, err := time.LoadLocation(tz)
	if err != nil || loc == nil {
		return time.UTC
	}
	return loc
}

func sameLocalDate(a, b time.Time, loc *time.Location) bool {
	ay, am, ad := a.In(loc).Date()
	by, bm, bd := b.In(loc).Date()
	return ay == by && am == bm && ad == bd
}

// dayNumberOf is the 1-based competition day (venue-local calendar date) `t`
// falls on, using the same numbering the end-of-competition report uses.
func dayNumberOf(ctx context.Context, s store.Store, compID string, t time.Time) (int, error) {
	comp, err := s.GetCompetition(ctx, compID)
	if err != nil {
		return 0, err
	}
	rows, err := s.AllActivities(ctx, compID)
	if err != nil {
		return 0, err
	}
	tz := ""
	if comp != nil {
		tz = comp.Timezone
	}
	return dayIndexer(rows, loadLoc(tz))(t), nil
}

// autoEndDayIfLast marks the room's day ended the moment `closed` (the
// activity Finish just closed out) is the last round scheduled for its
// calendar day -- i.e. NextPending is empty or falls on a different day.
// A no-op if the day is already marked ended.
func autoEndDayIfLast(ctx context.Context, tx store.Store, compID string, roomID int64, closed store.Activity, at time.Time) error {
	next, err := tx.NextPending(ctx, compID, roomID)
	if err != nil {
		return err
	}
	if next != nil {
		comp, err := tx.GetCompetition(ctx, compID)
		if err != nil {
			return err
		}
		tz := ""
		if comp != nil {
			tz = comp.Timezone
		}
		if sameLocalDate(closed.ScheduledStart, next.ScheduledStart, loadLoc(tz)) {
			return nil // more rounds today
		}
	}
	marks, err := tx.DayMarksForRoom(ctx, compID, roomID)
	if err != nil {
		return err
	}
	if dayEnded(marks) {
		return nil
	}
	return tx.AddDayMark(ctx, compID, roomID, "day_end", at)
}

// autoStartDayIfEnded clears a room's day-ended mark the moment it picks a
// round back up via Advance, regardless of which calendar day that round
// falls on -- resuming IS the "start of day" event, whenever it happens.
func autoStartDayIfEnded(ctx context.Context, tx store.Store, compID string, roomID int64, at time.Time) error {
	marks, err := tx.DayMarksForRoom(ctx, compID, roomID)
	if err != nil {
		return err
	}
	if !dayEnded(marks) {
		return nil
	}
	return tx.AddDayMark(ctx, compID, roomID, "day_start", at)
}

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
func RoomDayEnded(ctx context.Context, s store.Store, compID string, roomID int64) (bool, error) {
	marks, err := s.DayMarksForRoom(ctx, compID, roomID)
	if err != nil {
		return false, err
	}
	return dayEnded(marks), nil
}

func MarkDayEnd(ctx context.Context, s store.Store, compID string, roomID int64) (*DayMarkResult, error) {
	return markDay(ctx, s, compID, roomID, "day_end", true)
}

func MarkDayStart(ctx context.Context, s store.Store, compID string, roomID int64) (*DayMarkResult, error) {
	return markDay(ctx, s, compID, roomID, "day_start", false)
}

// AdjustDayMark corrects the timestamp of a room's most recent day_end/
// day_start mark (e.g. Finish auto-marked the day ended a few minutes late).
// Whichever mark is last -- an end or a start -- is the one adjusted; there's
// no separate "which one did you mean", since only the last one is ever
// user-visible (as DayEndedAt on the idle-room card) or worth correcting.
func AdjustDayMark(ctx context.Context, s store.Store, compID string, roomID int64, at time.Time) (*DayMarkResult, error) {
	var res *DayMarkResult
	err := s.WithTx(ctx, func(tx store.Store) error {
		marks, err := tx.DayMarksForRoom(ctx, compID, roomID)
		if err != nil {
			return err
		}
		if len(marks) == 0 {
			return ErrNoDayMarks
		}
		last := marks[len(marks)-1]
		if err := tx.SetDayMarkTime(ctx, last.ID, at); err != nil {
			return err
		}
		res = &DayMarkResult{RoomID: roomID, Action: last.Action, OccurredAt: iso(at)}
		return nil
	})
	return res, err
}

func markDay(ctx context.Context, s store.Store, compID string, roomID int64, action string, wantEnded bool) (*DayMarkResult, error) {
	var res *DayMarkResult
	err := s.WithTx(ctx, func(tx store.Store) error {
		marks, err := tx.DayMarksForRoom(ctx, compID, roomID)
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
		if err := tx.AddDayMark(ctx, compID, roomID, action, t); err != nil {
			return err
		}
		res = &DayMarkResult{RoomID: roomID, Action: action, OccurredAt: iso(t)}
		return nil
	})
	return res, err
}
