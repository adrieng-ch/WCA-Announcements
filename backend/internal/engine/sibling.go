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
	solo := &SiblingStatus{Solo: true, InSync: true, Siblings: []SiblingDTO{}, WaitingOn: []string{}, StartedWithoutUs: []string{}}
	if basis == nil {
		return solo, nil
	}
	bk := basisKind
	solo.Basis = &bk
	if basis.RoundCode == nil {
		return solo, nil
	}
	myRound := *basis.RoundCode
	solo.RoundCode = &myRound

	sgID, ok, err := s.SyncGroupID(ctx, compID, roomID, myRound)
	if err != nil {
		return nil, err
	}
	if !ok {
		return solo, nil
	}

	others, err := s.OtherRoomsInSyncGroup(ctx, compID, sgID, roomID)
	if err != nil {
		return nil, err
	}
	// ponytail: scans every activity per room view; fine at comp scale
	// (hundreds of rows), add a per-room/round_code query if it ever isn't.
	all, err := s.AllActivities(ctx, compID)
	if err != nil {
		return nil, err
	}
	started := map[int64]bool{} // room id -> has started myRound
	for _, a := range all {
		if a.RoundCode != nil && *a.RoundCode == myRound && a.Status != "pending" {
			started[a.RoomID] = true
		}
	}
	siblings := make([]SiblingDTO, 0, len(others))
	waiting, ahead := []string{}, []string{}
	for _, r := range others {
		theirCur, err := s.CurrentActivity(ctx, compID, r.ID)
		if err != nil {
			return nil, err
		}
		var theirRound *string
		if theirCur != nil {
			theirRound = theirCur.RoundCode
		}
		synced := started[r.ID] == started[roomID]
		siblings = append(siblings, SiblingDTO{Room: r.Name, RoundCode: theirRound, Synced: synced})
		switch {
		case started[roomID] && !started[r.ID]:
			waiting = append(waiting, r.Name)
		case !started[roomID] && started[r.ID]:
			ahead = append(ahead, r.Name)
		}
	}
	return &SiblingStatus{
		Basis: &bk, RoundCode: &myRound, Solo: len(siblings) == 0,
		InSync: len(waiting) == 0 && len(ahead) == 0, Siblings: siblings,
		WaitingOn: waiting, StartedWithoutUs: ahead,
	}, nil
}

// SiblingStatusOf is the exported read-only wrapper.
func SiblingStatusOf(ctx context.Context, s store.Store, compID string, roomID int64) (*SiblingStatus, error) {
	return siblingStatus(ctx, s, compID, roomID)
}
