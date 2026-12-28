package engine

import (
	"sort"
	"time"

	"wcaannounce/internal/store"
)

// Simultaneous starts. WCA regulations: when a round is split across
// parallel stages, each stage's groups scheduled at the same time must start
// together. Nothing enforces it (see CLAUDE.md, "why we don't enforce it");
// these only surface it: live on the console (parallelStartedOf), and after
// the comp in the cleanup (to explain or correct) and the report (for the
// delegate report).
//
// Parallel = same round_code, same scheduled start, different rooms. A
// round the schedule itself staggers across stages (wcif.Mismatch) has
// different scheduled starts, so it never pairs up.

// desyncThreshold: starts further apart than this are flagged; below it is
// ordinary jitter between two people clicking.
const desyncThreshold = 3 * time.Minute

type parallelSlot struct {
	RoundCode      string
	ScheduledStart time.Time
	Acts           []store.Activity // each stage's first start in the slot, earliest first
	Spread         time.Duration    // latest start - earliest start
}

// desyncSlots: every parallel slot whose stages' recorded starts spread
// more than desyncThreshold, by scheduled start then round.
func desyncSlots(rows []store.Activity) []parallelSlot {
	type key struct {
		code  string
		start int64
	}
	by := map[key][]store.Activity{}
	for _, a := range rows {
		if a.IsRound && a.RoundCode != nil && a.ActualStart != nil {
			k := key{*a.RoundCode, a.ScheduledStart.UnixNano()}
			by[k] = append(by[k], a)
		}
	}
	var out []parallelSlot
	for k, all := range by {
		// each stage's first start in the slot: a stage can have several
		// groups scheduled at the same time and run them back to back
		firstOf := map[int64]store.Activity{}
		for _, a := range all {
			if f, ok := firstOf[a.RoomID]; !ok || a.ActualStart.Before(*f.ActualStart) {
				firstOf[a.RoomID] = a
			}
		}
		if len(firstOf) < 2 {
			continue
		}
		acts := make([]store.Activity, 0, len(firstOf))
		for _, a := range firstOf {
			acts = append(acts, a)
		}
		sort.Slice(acts, func(i, j int) bool { return acts[i].ActualStart.Before(*acts[j].ActualStart) })
		spread := acts[len(acts)-1].ActualStart.Sub(*acts[0].ActualStart)
		if spread > desyncThreshold {
			out = append(out, parallelSlot{RoundCode: k.code, ScheduledStart: time.Unix(0, k.start).UTC(), Acts: acts, Spread: spread})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ScheduledStart.Equal(out[j].ScheduledStart) {
			return out[i].ScheduledStart.Before(out[j].ScheduledStart)
		}
		return out[i].RoundCode < out[j].RoundCode
	})
	return out
}

// ParallelStartedDTO : other stages already started the group this room is
// about to start (its next pending round activity) -- the console warns
// before the click that would make the starts non-simultaneous.
type ParallelStartedDTO struct {
	Rooms     []string `json:"rooms"`
	StartedAt string   `json:"started_at"` // the earliest of their starts
}

// parallelStartedOf: for the room's next pending round activity, the other
// stages that already started their parallel group. nil if none did, if
// the room has nothing pending, or if this room already started that slot
// itself (a stage can have several groups scheduled at the same time).
func parallelStartedOf(next *store.Activity, all []store.Activity) *ParallelStartedDTO {
	if next == nil || next.RoundCode == nil {
		return nil
	}
	sameSlot := func(a store.Activity) bool {
		return a.RoundCode != nil && *a.RoundCode == *next.RoundCode && a.ScheduledStart.Equal(next.ScheduledStart)
	}
	for _, a := range all {
		if a.RoomID == next.RoomID && sameSlot(a) && a.ActualStart != nil {
			return nil
		}
	}
	var out *ParallelStartedDTO
	var first time.Time
	for _, a := range all {
		if a.RoomID == next.RoomID || !sameSlot(a) || a.ActualStart == nil {
			continue
		}
		if out == nil {
			out = &ParallelStartedDTO{Rooms: []string{}}
		}
		out.Rooms = append(out.Rooms, a.RoomName)
		if first.IsZero() || a.ActualStart.Before(first) {
			first = *a.ActualStart
		}
	}
	if out != nil {
		sort.Strings(out.Rooms)
		out.StartedAt = iso(first)
	}
	return out
}
