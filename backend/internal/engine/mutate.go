package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"wcaannounce/internal/store"
	"wcaannounce/internal/wcif"
)

// ---- manual time adjustment ----

type AdjustResult struct {
	ActivityID     int64   `json:"activity_id"`
	ActualStartUTC *string `json:"actual_start_utc"`
	ActualEndUTC   *string `json:"actual_end_utc"`
}

// AdjustTimes corrects the recorded actual_start / actual_end of a running or
// finished activity (e.g. the organizer clicked Advance a few minutes after
// the round really began). start is required; end only for a finished
// activity, and must not precede start.
//
// A logistics block (lunch, ...) is never Advanced through, so it has no
// times of its own; giving it both start and end records when it really
// happened (the post-comp cleanup does this) and marks it done. It never
// touches the room pointer: LatestDone/NextPending only consider rounds.
func AdjustTimes(ctx context.Context, s store.Store, compID string, id int64, start, end *time.Time) (*AdjustResult, error) {
	var res *AdjustResult
	err := s.WithTx(ctx, func(tx store.Store) error {
		a, err := tx.ActivityByID(ctx, compID, id)
		if err != nil {
			return err
		}
		if a == nil {
			return fmt.Errorf("%w: %d", ErrActivityNotFound, id)
		}
		if start == nil {
			return fmt.Errorf("%w: actual_start is required", ErrCannotAdjust)
		}
		if end != nil && end.Before(*start) {
			return fmt.Errorf("%w: end is before start", ErrCannotAdjust)
		}
		if !a.IsRound {
			if end == nil {
				return fmt.Errorf("%w: a logistics block needs both start and end", ErrCannotAdjust)
			}
			if err := tx.MarkCurrent(ctx, compID, id, *start); err != nil {
				return err
			}
			if err := tx.MarkDone(ctx, compID, id, *end); err != nil {
				return err
			}
		} else {
			if a.Status != "current" && a.Status != "done" {
				return ErrCannotAdjust
			}
			if a.Status == "current" && end != nil {
				return fmt.Errorf("%w: a running activity has no end time yet", ErrCannotAdjust)
			}
			if err := tx.SetActualTimes(ctx, compID, id, start, end); err != nil {
				return err
			}
		}
		if err := tx.AddAnnouncement(ctx, compID, a.RoomID, id, "adjust", now()); err != nil {
			return err
		}
		res = &AdjustResult{ActivityID: id, ActualStartUTC: isop(start), ActualEndUTC: isop(end)}
		return nil
	})
	return res, err
}

// ---- notes ----

// maxNoteLen bounds a schedule-line note: a sentence or two, not an essay.
const maxNoteLen = 500

// SetNote writes the free-text note on one schedule line (e.g. why it ran
// late); an empty note deletes it. by is who wrote it, shown in the report.
// Any activity, at any status: a note can explain why a round never ran.
func SetNote(ctx context.Context, s store.Store, compID string, id int64, note, by string) error {
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > maxNoteLen {
		return fmt.Errorf("%w (max %d characters)", ErrNoteTooLong, maxNoteLen)
	}
	return s.WithTx(ctx, func(tx store.Store) error {
		a, err := tx.ActivityByID(ctx, compID, id)
		if err != nil {
			return err
		}
		if a == nil {
			return fmt.Errorf("%w: %d", ErrActivityNotFound, id)
		}
		return tx.SetActivityNote(ctx, compID, store.ActivityNote{ActivityID: id, Note: note, UpdatedAt: now(), UpdatedBy: by})
	})
}

// ---- manual countdown (e.g. FMC's 60-minute writing time) ----
//
// Tied to the room's current activity, not the room itself: once the room
// advances past it, it's simply no longer current and stops showing up --
// no explicit clear-on-advance needed. Never started implicitly by Advance.

type TimerResult struct {
	RoomID         int64   `json:"room_id"`
	ActivityID     int64   `json:"activity_id"`
	TimerStartedAt *string `json:"timer_started_at"`
}

// StartTimer starts (or restarts) the countdown on a room's current activity.
func StartTimer(ctx context.Context, s store.Store, compID string, roomID int64, expected *int64) (*TimerResult, error) {
	return setTimer(ctx, s, compID, roomID, expected, "timer_start")
}

// ClearTimer hides a running countdown; its start time is kept for ResumeTimer.
func ClearTimer(ctx context.Context, s store.Store, compID string, roomID int64, expected *int64) (*TimerResult, error) {
	return setTimer(ctx, s, compID, roomID, expected, "timer_clear")
}

// ResumeTimer un-hides a cleared countdown with its original start time, as
// if it had never been cleared.
func ResumeTimer(ctx context.Context, s store.Store, compID string, roomID int64, expected *int64) (*TimerResult, error) {
	return setTimer(ctx, s, compID, roomID, expected, "timer_resume")
}

func setTimer(ctx context.Context, s store.Store, compID string, roomID int64, expected *int64, action string) (*TimerResult, error) {
	var res *TimerResult
	err := s.WithTx(ctx, func(tx store.Store) error {
		cur, err := tx.CurrentActivity(ctx, compID, roomID)
		if err != nil {
			return err
		}
		if err := checkExpected(cur, expected); err != nil {
			return err
		}
		if cur == nil {
			return fmt.Errorf("%w to time: room %d", ErrNoCurrentActivity, roomID)
		}
		t := now()
		var at *time.Time
		switch action {
		case "timer_start":
			at = &t
			err = tx.SetTimerStart(ctx, compID, cur.ID, at)
		case "timer_clear":
			err = tx.SetTimerHidden(ctx, compID, cur.ID, true)
		case "timer_resume":
			if cur.TimerStartedAt == nil {
				return fmt.Errorf("%w: room %d", ErrNoTimerToResume, roomID)
			}
			at = cur.TimerStartedAt
			err = tx.SetTimerHidden(ctx, compID, cur.ID, false)
		}
		if err != nil {
			return err
		}
		if err := tx.AddAnnouncement(ctx, compID, roomID, cur.ID, action, t); err != nil {
			return err
		}
		res = &TimerResult{RoomID: roomID, ActivityID: cur.ID, TimerStartedAt: isop(at)}
		return nil
	})
	return res, err
}

// ---- reconcile: merge a fresh WCIF into the live DB ----

type ReconcileResult struct {
	Added          int             `json:"added"`    // new activities inserted
	Updated        int             `json:"updated"`  // existing activities re-timed / renamed / moved
	Removed        int             `json:"removed"`  // pending activities deleted (never ran)
	Orphaned       int             `json:"orphaned"` // done/current activities dropped from the schedule but kept for the report
	NewRooms       int             `json:"new_rooms"`
	ScheduleErrors []wcif.Mismatch `json:"schedule_errors"`
}

// Reconcile applies a delegate's mid-competition schedule edits (reordered
// rounds, added/removed groups or rounds) without wiping actual-time state.
// It must be the SAME competition that is already loaded under compID.
func Reconcile(ctx context.Context, s store.Store, compID string, ing *wcif.Ingested, wcifPath string) (*ReconcileResult, error) {
	if ing.CompetitionID != compID {
		return nil, fmt.Errorf("%w (loaded %q, got %q -- use setup instead)",
			ErrDifferentCompetition, compID, ing.CompetitionID)
	}
	groups, mismatches := wcif.BuildSyncGroups(ing)
	if mismatches == nil {
		mismatches = []wcif.Mismatch{}
	}
	errsJSON, _ := json.Marshal(mismatches)
	ops := ing.OperatorWCAUserIDs
	if ops == nil {
		ops = []int64{}
	}
	opsJSON, _ := json.Marshal(ops)

	res := &ReconcileResult{ScheduleErrors: mismatches}
	err := s.WithTx(ctx, func(tx store.Store) error {
		comp, err := tx.GetCompetition(ctx, compID)
		if err != nil {
			return err
		}
		if comp == nil {
			return ErrCompetitionNotLoaded
		}

		rooms, err := tx.ListRooms(ctx, compID)
		if err != nil {
			return err
		}
		haveRoom := map[int64]bool{}
		for _, r := range rooms {
			haveRoom[r.ID] = true
		}
		existing, err := tx.AllActivities(ctx, compID)
		if err != nil {
			return err
		}
		haveAct := make(map[int64]store.Activity, len(existing))
		for _, a := range existing {
			haveAct[a.ID] = a
		}

		type flat struct {
			a      wcif.ScheduledActivity
			roomID int64
		}
		newActs := map[int64]flat{}
		for _, room := range ing.Rooms {
			if !haveRoom[room.RoomID] {
				if err := tx.InsertRoom(ctx, compID, store.Room{ID: room.RoomID, Name: room.RoomName}); err != nil {
					return err
				}
				haveRoom[room.RoomID] = true
				res.NewRooms++
			}
			for _, a := range room.Activities {
				newActs[a.ID] = flat{a, room.RoomID}
			}
		}

		for id, nf := range newActs {
			a := nf.a
			sa := store.Activity{
				ID: id, RoomID: nf.roomID, ActivityCode: a.ActivityCode, Name: a.Name,
				IsRound: a.IsRound, RoundCode: strp(a.RoundCode), GroupNumber: int32p(a.GroupNumber),
				RoundName: strp(a.RoundName), ScheduledStart: a.StartUTC, ScheduledEnd: a.EndUTC,
				Status: "pending",
			}
			if old, ok := haveAct[id]; ok {
				// An activity that already started stays on the stage it ran
				// on: moving a running group would leave two current
				// activities on the new stage and an idle one behind.
				if old.Status != "pending" {
					sa.RoomID = old.RoomID
				}
				if err := tx.UpdateActivitySchedule(ctx, compID, sa); err != nil {
					return err
				}
				res.Updated++
			} else {
				if err := tx.InsertActivity(ctx, compID, sa); err != nil {
					return err
				}
				res.Added++
			}
		}

		for id, old := range haveAct {
			if _, ok := newActs[id]; ok {
				continue
			}
			if old.Status == "pending" {
				if err := tx.DeleteActivity(ctx, compID, id); err != nil {
					return err
				}
				res.Removed++
			} else {
				if err := tx.SetInSchedule(ctx, compID, id, false); err != nil {
					return err
				}
				res.Orphaned++
			}
		}

		// sync groups + assignments are derived -- rebuild wholesale
		if err := insertAssignments(ctx, tx, compID, ing); err != nil {
			return err
		}
		if err := tx.ClearSyncGroups(ctx, compID); err != nil {
			return err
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

		if err := tx.UpsertCompetition(ctx, store.Competition{
			ID: compID, Name: ing.Name, Timezone: ing.Timezone,
			WCIFPath: wcifPathOr(wcifPath, comp.WCIFPath), ScheduleErrorsRaw: string(errsJSON), AuthorizedIDsRaw: string(opsJSON),
		}); err != nil {
			return err
		}
		return tx.RederiveRoomPointers(ctx, compID)
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func wcifPathOr(newPath, existing string) string {
	if newPath != "" {
		return newPath
	}
	return existing
}
