// Package engine is the advance/finish/revert state machine and the read
// model + end-of-competition report. Port of the Python state_machine.py.
//
// The unit of state is the ROOM within a COMPETITION: every room owns an
// independent pointer and walks its own time-ordered queue. advance/finish/
// revert do zero cross-room validation. SiblingStatus is a non-blocking hint
// for the UI. See CLAUDE.md for why the hard cross-stage gate was removed.
//
// Every exported function takes a competitionID (the WCA competition id) so
// several competitions can be loaded and operated on at once -- see
// store.Store's doc comment for why that scope has to reach this deep.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"wcaannounce/internal/store"
	"wcaannounce/internal/wcif"
)

var (
	ErrNoNextActivity       = errors.New("room has nothing left to advance to")
	ErrNoCurrentActivity    = errors.New("room has no current activity")
	ErrNothingToRevert      = errors.New("room has nothing to revert")
	ErrNoTimerToResume      = errors.New("no cleared timer to resume")
	ErrStaleView            = errors.New("this stage was changed on another device -- reload")
	ErrActivityNotFound     = errors.New("no such activity")
	ErrCannotAdjust         = errors.New("can only adjust the times of a running or finished activity")
	ErrNoteTooLong          = errors.New("note is too long")
	ErrDifferentCompetition = errors.New("that WCIF is for a different competition")
	ErrCompetitionNotLoaded = errors.New("no competition loaded with this id -- use setup first")
)

// now is a var so simulations can drive a fake clock.
var now = func() time.Time { return time.Now().UTC() }

// checkExpected implements optimistic concurrency: if the caller passed the
// activity id it believes is current (0 for none) and it no longer matches,
// someone else moved the stage first.
func checkExpected(cur *store.Activity, expected *int64) error {
	if expected == nil {
		return nil
	}
	var curID int64
	if cur != nil {
		curID = cur.ID
	}
	if curID != *expected {
		return ErrStaleView
	}
	return nil
}

func strp(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func int32p(p *int) *int32 {
	if p == nil {
		return nil
	}
	v := int32(*p)
	return &v
}

// insertAssignments clears and reloads the competitor/scrambler/runner
// assignments. They are derived data with no state, so seed and reconcile
// both rebuild them wholesale.
func insertAssignments(ctx context.Context, tx store.Store, compID string, ing *wcif.Ingested) error {
	if err := tx.ClearAssignments(ctx, compID); err != nil {
		return err
	}
	for _, a := range ing.Assignments {
		if err := tx.InsertAssignment(ctx, compID, store.Assignment{
			ActivityID: a.ActivityID, PersonName: a.PersonName, Role: a.Role, Station: int32p(a.Station),
		}); err != nil {
			return err
		}
	}
	return nil
}

// Seed (re)loads one competition from a parsed WCIF: wipes just that
// competition's own rows (never another's) and reloads from scratch. Never
// TRUNCATEs -- every other competition ever loaded is untouched.
func Seed(ctx context.Context, s store.Store, ing *wcif.Ingested, wcifPath string) error {
	compID := ing.CompetitionID
	groups, mismatches := wcif.BuildSyncGroups(ing)
	if mismatches == nil {
		mismatches = []wcif.Mismatch{}
	}
	errsJSON, _ := json.Marshal(mismatches) // always a JSON array, never "null"

	ops := ing.OperatorWCAUserIDs
	if ops == nil {
		ops = []int64{}
	}
	opsJSON, _ := json.Marshal(ops)

	return s.WithTx(ctx, func(tx store.Store) error {
		if err := tx.ResetCompetition(ctx, compID); err != nil {
			return err
		}
		if err := tx.UpsertCompetition(ctx, store.Competition{
			ID: compID, Name: ing.Name, Timezone: ing.Timezone,
			WCIFPath: wcifPath, ScheduleErrorsRaw: string(errsJSON), AuthorizedIDsRaw: string(opsJSON),
		}); err != nil {
			return err
		}
		for _, room := range ing.Rooms {
			if err := tx.InsertRoom(ctx, compID, store.Room{ID: room.RoomID, Name: room.RoomName}); err != nil {
				return err
			}
			for _, a := range room.Activities {
				if err := tx.InsertActivity(ctx, compID, store.Activity{
					ID: a.ID, RoomID: room.RoomID, ActivityCode: a.ActivityCode, Name: a.Name,
					IsRound: a.IsRound, RoundCode: strp(a.RoundCode), GroupNumber: int32p(a.GroupNumber),
					RoundName: strp(a.RoundName), ScheduledStart: a.StartUTC, ScheduledEnd: a.EndUTC,
					Status: "pending",
				}); err != nil {
					return err
				}
			}
		}
		for i, g := range groups {
			sgID := int64(i + 1)
			if err := tx.InsertSyncGroup(ctx, compID, store.SyncGroup{ID: sgID, RoundCode: g.RoundCode, ScheduledStart: g.StartUTC}); err != nil {
				return err
			}
			for _, m := range g.Members {
				if err := tx.InsertSyncGroupRoom(ctx, compID, sgID, m.RoomID); err != nil {
					return err
				}
			}
		}
		return insertAssignments(ctx, tx, compID, ing)
	})
}

// AdvanceResult / FinishResult / RevertResult are returned to the HTTP layer.
type AdvanceResult struct {
	RoomID             int64          `json:"room_id"`
	ActivityID         int64          `json:"activity_id"`
	ActivityCode       string         `json:"activity_code"`
	Name               string         `json:"name"`
	PreviousActivityID *int64         `json:"previous_activity_id"`
	SiblingStatus      *SiblingStatus `json:"sibling_status"`
}

type FinishResult struct {
	RoomID             int64  `json:"room_id"`
	FinishedActivityID int64  `json:"finished_activity_id"`
	Name               string `json:"name"`
}

type RevertResult struct {
	RoomID             int64  `json:"room_id"`
	RevertedActivityID *int64 `json:"reverted_activity_id,omitempty"`
	ReopenedActivityID *int64 `json:"reopened_activity_id,omitempty"`
	RestoredActivityID *int64 `json:"restored_activity_id"`
	RestoredName       string `json:"restored_name"`
}

// Advance moves this room's pointer to its next pending activity.
func Advance(ctx context.Context, s store.Store, compID string, roomID int64, expected *int64) (*AdvanceResult, error) {
	var res *AdvanceResult
	err := s.WithTx(ctx, func(tx store.Store) error {
		cur, err := tx.CurrentActivity(ctx, compID, roomID)
		if err != nil {
			return err
		}
		if err := checkExpected(cur, expected); err != nil {
			return err
		}
		next, err := tx.NextPending(ctx, compID, roomID)
		if err != nil {
			return err
		}
		if next == nil {
			return fmt.Errorf("%w: room %d", ErrNoNextActivity, roomID)
		}
		t := now()
		var prevID *int64
		if cur != nil {
			if err := tx.MarkDone(ctx, compID, cur.ID, t); err != nil {
				return err
			}
			prevID = &cur.ID
		}
		if err := tx.MarkCurrent(ctx, compID, next.ID, t); err != nil {
			return err
		}
		if err := tx.SetRoomPointer(ctx, compID, roomID, &next.ID); err != nil {
			return err
		}
		if err := tx.AddAnnouncement(ctx, compID, roomID, next.ID, "advance", t); err != nil {
			return err
		}
		if err := autoStartDayIfEnded(ctx, tx, compID, roomID, t); err != nil {
			return err
		}
		ss, err := siblingStatus(ctx, tx, compID, roomID)
		if err != nil {
			return err
		}
		res = &AdvanceResult{
			RoomID: roomID, ActivityID: next.ID, ActivityCode: next.ActivityCode,
			Name: next.Name, PreviousActivityID: prevID, SiblingStatus: ss,
		}
		return nil
	})
	return res, err
}

// Finish closes a room's last running item out: current -> done with a real
// actual_end, pointer cleared. Makes the report read as complete.
func Finish(ctx context.Context, s store.Store, compID string, roomID int64, expected *int64) (*FinishResult, error) {
	var res *FinishResult
	err := s.WithTx(ctx, func(tx store.Store) error {
		cur, err := tx.CurrentActivity(ctx, compID, roomID)
		if err != nil {
			return err
		}
		if err := checkExpected(cur, expected); err != nil {
			return err
		}
		if cur == nil {
			return fmt.Errorf("%w to finish: room %d", ErrNoCurrentActivity, roomID)
		}
		t := now()
		if err := tx.MarkDone(ctx, compID, cur.ID, t); err != nil {
			return err
		}
		if err := tx.SetRoomPointer(ctx, compID, roomID, nil); err != nil {
			return err
		}
		if err := tx.AddAnnouncement(ctx, compID, roomID, cur.ID, "finish", t); err != nil {
			return err
		}
		if err := autoEndDayIfLast(ctx, tx, compID, roomID, *cur, t); err != nil {
			return err
		}
		res = &FinishResult{RoomID: roomID, FinishedActivityID: cur.ID, Name: cur.Name}
		return nil
	})
	return res, err
}

// Revert undoes this room's last state change: an advance (advanced item ->
// pending, previous restored to current keeping its actual_start) or a finish
// (finished item -> current, actual_end cleared).
func Revert(ctx context.Context, s store.Store, compID string, roomID int64, expected *int64) (*RevertResult, error) {
	var res *RevertResult
	err := s.WithTx(ctx, func(tx store.Store) error {
		cur, err := tx.CurrentActivity(ctx, compID, roomID)
		if err != nil {
			return err
		}
		if err := checkExpected(cur, expected); err != nil {
			return err
		}
		t := now()
		if cur == nil {
			last, err := tx.LastAnnouncement(ctx, compID, roomID)
			if err != nil {
				return err
			}
			if last != nil && last.Action == "finish" {
				if err := tx.RestoreCurrent(ctx, compID, last.ActivityID); err != nil {
					return err
				}
				if err := tx.SetRoomPointer(ctx, compID, roomID, &last.ActivityID); err != nil {
					return err
				}
				// Undoing the Finish that closed the day also undoes the
				// day_end it auto-marked (nothing has happened since).
				marks, err := tx.DayMarksForRoom(ctx, compID, roomID)
				if err != nil {
					return err
				}
				if dayEnded(marks) {
					if err := tx.DeleteDayMark(ctx, marks[len(marks)-1].ID); err != nil {
						return err
					}
				}
				if err := tx.AddAnnouncement(ctx, compID, roomID, last.ActivityID, "revert", t); err != nil {
					return err
				}
				a, _ := tx.ActivityByID(ctx, compID, last.ActivityID)
				id := last.ActivityID
				res = &RevertResult{RoomID: roomID, ReopenedActivityID: &id, RestoredActivityID: &id}
				if a != nil {
					res.RestoredName = a.Name
				}
				return nil
			}
			return fmt.Errorf("%w: room %d", ErrNothingToRevert, roomID)
		}

		prev, err := tx.LatestDone(ctx, compID, roomID)
		if err != nil {
			return err
		}
		if err := tx.MarkPending(ctx, compID, cur.ID); err != nil {
			return err
		}
		if prev != nil {
			if err := tx.RestoreCurrent(ctx, compID, prev.ID); err != nil {
				return err
			}
			if err := tx.SetRoomPointer(ctx, compID, roomID, &prev.ID); err != nil {
				return err
			}
		} else {
			if err := tx.SetRoomPointer(ctx, compID, roomID, nil); err != nil {
				return err
			}
		}
		if err := tx.AddAnnouncement(ctx, compID, roomID, cur.ID, "revert", t); err != nil {
			return err
		}
		reverted := cur.ID
		res = &RevertResult{RoomID: roomID, RevertedActivityID: &reverted}
		if prev != nil {
			res.RestoredActivityID = &prev.ID
			res.RestoredName = prev.Name
		}
		return nil
	})
	return res, err
}
