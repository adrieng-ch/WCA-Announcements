package engine

import (
	"context"

	"wcaannounce/internal/store"
)

// siblingStatus: for the ROUND this room is currently running (or its next
// pending round if not started), compare against the other stages scheduled
// to start that same round at the same time. "Out of sync" means exactly one
// side has STARTED the round (any of its activities for that round_code is
// current/done) and the other hasn't yet:
//   - this room started, a sibling hasn't -> WaitingOn that sibling
//   - a sibling started, this room hasn't -> StartedWithoutUs that sibling
//
// Neither started (before the round) or both started (incl. one already
// finished) is in sync. Group-aware: compares round_code, never the group.
//
// A room still running an earlier round also gets NextStarted when a
// sibling already started the room's NEXT round (it's running late).
// Purely a UI hint; nothing here gates advance().
func siblingStatus(ctx context.Context, s store.Store, compID string, roomID int64) (*SiblingStatus, error) {
	cur, err := s.CurrentActivity(ctx, compID, roomID)
	if err != nil {
		return nil, err
	}
	basis := cur
	basisKind := "current"
	if basis == nil {
		np, err := s.NextPending(ctx, compID, roomID)
		if err != nil {
			return nil, err
		}
		basis = np
		basisKind = "next_pending"
	}
	out := &SiblingStatus{Solo: true, InSync: true, Siblings: []SiblingDTO{}, WaitingOn: []string{}, StartedWithoutUs: []string{}}
	if basis == nil {
		return out, nil
	}
	bk := basisKind
	out.Basis = &bk
	if basis.RoundCode == nil {
		return out, nil
	}
	myRound := *basis.RoundCode
	out.RoundCode = &myRound

	// ponytail: scans every activity per room view; fine at comp scale
	// (hundreds of rows), add a per-room/round_code query if it ever isn't.
	all, err := s.AllActivities(ctx, compID)
	if err != nil {
		return nil, err
	}
	if cur != nil {
		if out.NextStarted, err = nextStarted(ctx, s, compID, roomID, myRound, all); err != nil {
			return nil, err
		}
	}

	others, err := siblingRooms(ctx, s, compID, roomID, myRound)
	if err != nil {
		return nil, err
	}
	started := startedBy(all, myRound)
	for _, r := range others {
		theirCur, err := s.CurrentActivity(ctx, compID, r.ID)
		if err != nil {
			return nil, err
		}
		var theirRound *string
		if theirCur != nil {
			theirRound = theirCur.RoundCode
		}
		out.Siblings = append(out.Siblings, SiblingDTO{Room: r.Name, RoundCode: theirRound, Synced: started[r.ID] == started[roomID]})
		switch {
		case started[roomID] && !started[r.ID]:
			out.WaitingOn = append(out.WaitingOn, r.Name)
		case !started[roomID] && started[r.ID]:
			out.StartedWithoutUs = append(out.StartedWithoutUs, r.Name)
		}
	}
	out.Solo = len(out.Siblings) == 0
	out.InSync = len(out.WaitingOn) == 0 && len(out.StartedWithoutUs) == 0
	return out, nil
}

// siblingRooms: the other rooms scheduled to start roundCode together with
// this one (none if it's not split, or its starts mismatch).
func siblingRooms(ctx context.Context, s store.Store, compID string, roomID int64, roundCode string) ([]store.Room, error) {
	sgID, ok, err := s.SyncGroupID(ctx, compID, roomID, roundCode)
	if err != nil || !ok {
		return nil, err
	}
	return s.OtherRoomsInSyncGroup(ctx, compID, sgID, roomID)
}

// startedBy: room id -> has started roundCode (any activity of it not pending).
func startedBy(all []store.Activity, roundCode string) map[int64]bool {
	out := map[int64]bool{}
	for _, a := range all {
		if a.RoundCode != nil && *a.RoundCode == roundCode && a.Status != "pending" {
			out[a.RoomID] = true
		}
	}
	return out
}

// nextStarted: the room's next round after curRound (skipping the rest of
// curRound's groups), if a sibling has already started it.
func nextStarted(ctx context.Context, s store.Store, compID string, roomID int64, curRound string, all []store.Activity) (*NextStarted, error) {
	var next *store.Activity
	for i := range all {
		a := &all[i]
		if a.RoomID != roomID || !a.IsRound || a.Status != "pending" || a.RoundCode == nil || *a.RoundCode == curRound {
			continue
		}
		if next == nil || a.ScheduledStart.Before(next.ScheduledStart) {
			next = a
		}
	}
	if next == nil {
		return nil, nil
	}
	others, err := siblingRooms(ctx, s, compID, roomID, *next.RoundCode)
	if err != nil {
		return nil, err
	}
	started := startedBy(all, *next.RoundCode)
	if started[roomID] {
		return nil, nil
	}
	var rooms []string
	for _, r := range others {
		if started[r.ID] {
			rooms = append(rooms, r.Name)
		}
	}
	if len(rooms) == 0 {
		return nil, nil
	}
	return &NextStarted{RoundCode: *next.RoundCode, RoundName: roundNameOf(*next), Rooms: rooms}, nil
}

// SiblingStatusOf is the exported read-only wrapper.
func SiblingStatusOf(ctx context.Context, s store.Store, compID string, roomID int64) (*SiblingStatus, error) {
	return siblingStatus(ctx, s, compID, roomID)
}
