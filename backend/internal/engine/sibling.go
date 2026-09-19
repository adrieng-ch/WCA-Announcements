package engine

import (
	"context"

	"wcaannounce/internal/store"
)

// siblingStatus: for the ROUND this room is currently running (or its next
// pending round if not started), report the other stages sharing that round's
// sync cluster and whether each is on the same round. Group-aware: it
// compares round_code, so two stages on different groups of the same round
// read as in sync. Purely a UI hint; nothing here gates advance().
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
	if basis == nil {
		return &SiblingStatus{Basis: nil, Solo: true, InSync: true, Siblings: []SiblingDTO{}, WaitingOn: []string{}}, nil
	}
	bk := basisKind
	if basis.RoundCode == nil {
		return &SiblingStatus{Basis: &bk, Solo: true, InSync: true, Siblings: []SiblingDTO{}, WaitingOn: []string{}}, nil
	}
	myRound := *basis.RoundCode

	sgID, ok, err := s.SyncGroupID(ctx, compID, roomID, myRound)
	if err != nil {
		return nil, err
	}
	if !ok {
		return &SiblingStatus{Basis: &bk, RoundCode: &myRound, Solo: true, InSync: true, Siblings: []SiblingDTO{}, WaitingOn: []string{}}, nil
	}

	others, err := s.OtherRoomsInSyncGroup(ctx, compID, sgID, roomID)
	if err != nil {
		return nil, err
	}
	siblings := make([]SiblingDTO, 0, len(others))
	waiting := []string{}
	for _, r := range others {
		theirCur, err := s.CurrentActivity(ctx, compID, r.ID)
		if err != nil {
			return nil, err
		}
		var theirRound *string
		if theirCur != nil {
			theirRound = theirCur.RoundCode
		}
		synced := theirRound != nil && *theirRound == myRound
		siblings = append(siblings, SiblingDTO{Room: r.Name, RoundCode: theirRound, Synced: synced})
		if !synced {
			waiting = append(waiting, r.Name)
		}
	}
	return &SiblingStatus{
		Basis: &bk, RoundCode: &myRound, Solo: len(siblings) == 0,
		InSync: len(waiting) == 0, Siblings: siblings, WaitingOn: waiting,
	}, nil
}

// SiblingStatusOf is the exported read-only wrapper.
func SiblingStatusOf(ctx context.Context, s store.Store, compID string, roomID int64) (*SiblingStatus, error) {
	return siblingStatus(ctx, s, compID, roomID)
}
