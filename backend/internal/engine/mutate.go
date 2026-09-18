package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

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
func AdjustTimes(ctx context.Context, s store.Store, id int64, start, end *time.Time) (*AdjustResult, error) {
	var res *AdjustResult
	err := s.WithTx(ctx, func(tx store.Store) error {
		a, err := tx.ActivityByID(ctx, id)
		if err != nil {
			return err
		}
		if a == nil {
			return fmt.Errorf("%w: %d", ErrActivityNotFound, id)
		}
		if a.Status != "current" && a.Status != "done" {
			return ErrCannotAdjust
		}
		if start == nil {
			return fmt.Errorf("%w: actual_start is required", ErrCannotAdjust)
		}
		if a.Status == "current" && end != nil {
			return fmt.Errorf("%w: a running activity has no end time yet", ErrCannotAdjust)
		}
		if end != nil && end.Before(*start) {
			return fmt.Errorf("%w: end is before start", ErrCannotAdjust)
		}
		if err := tx.SetActualTimes(ctx, id, start, end); err != nil {
			return err
		}
		if err := tx.AddAnnouncement(ctx, a.RoomID, id, "adjust", now()); err != nil {
			return err
		}
		res = &AdjustResult{ActivityID: id, ActualStartUTC: isop(start), ActualEndUTC: isop(end)}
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
// It must be the SAME competition that is currently loaded.
func Reconcile(ctx context.Context, s store.Store, ing *wcif.Ingested, wcifPath string) (*ReconcileResult, error) {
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
		meta, err := tx.Meta(ctx)
		if err != nil {
			return err
		}
		if meta["competition_id"] != ing.CompetitionID {
			return fmt.Errorf("%w (loaded %q, got %q -- use Change competition instead)",
				ErrDifferentCompetition, meta["competition_id"], ing.CompetitionID)
		}

		rooms, err := tx.ListRooms(ctx)
		if err != nil {
			return err
		}
		haveRoom := map[int64]bool{}
		for _, r := range rooms {
			haveRoom[r.ID] = true
		}
		existing, err := tx.AllActivities(ctx)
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
				if err := tx.InsertRoom(ctx, store.Room{ID: room.RoomID, Name: room.RoomName}); err != nil {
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
			if _, ok := haveAct[id]; ok {
				if err := tx.UpdateActivitySchedule(ctx, sa); err != nil {
					return err
				}
				res.Updated++
			} else {
				if err := tx.InsertActivity(ctx, sa); err != nil {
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
				if err := tx.DeleteActivity(ctx, id); err != nil {
					return err
				}
				res.Removed++
			} else {
				if err := tx.SetInSchedule(ctx, id, false); err != nil {
					return err
				}
				res.Orphaned++
			}
		}

		// sync groups + assignments are derived -- rebuild wholesale
		if err := insertAssignments(ctx, tx, ing); err != nil {
			return err
		}
		if err := tx.ClearSyncGroups(ctx); err != nil {
			return err
		}
		for i, g := range groups {
			sgID := int64(i + 1)
			if err := tx.InsertSyncGroup(ctx, store.SyncGroup{ID: sgID, RoundCode: g.RoundCode, ScheduledStart: g.StartUTC}); err != nil {
				return err
			}
			for _, m := range g.Members {
				if err := tx.InsertSyncGroupRoom(ctx, sgID, m.RoomID); err != nil {
					return err
				}
			}
		}

		for k, v := range map[string]string{
			"schedule_errors":     string(errsJSON),
			"authorized_user_ids": string(opsJSON),
			"timezone":            ing.Timezone,
		} {
			if err := tx.SetMeta(ctx, k, v); err != nil {
				return err
			}
		}
		if wcifPath != "" {
			_ = tx.SetMeta(ctx, "wcif_path", wcifPath)
		}
		return tx.RederiveRoomPointers(ctx)
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}
