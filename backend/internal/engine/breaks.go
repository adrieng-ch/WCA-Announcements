package engine

import (
	"sort"
	"time"

	"wcaannounce/internal/store"
)

// Venue-wide breaks. A WCIF puts lunch (and whatever logistics follow it,
// e.g. a side event) in ONE room, usually the main stage, yet every stage
// stops for it. Nothing ever clicks through a break, so when it really
// happened has to be read off the rounds around it, and per stage: Blue
// Stage may have broken ten minutes after Red.
//
// No rows are created for the other stages (activities are keyed by WCIF id
// and Reconcile would fight synthetic ones): the stored break gets its times
// through the cleanup, and the report derives a copy for every other stage
// from that stage's own rounds, so it follows any later correction.

// breakCodes are the logistics blocks that separate rounds venue-wide.
var breakCodes = map[string]bool{"other-lunch": true, "other-dinner": true}

// breakFill is when one stage stood still for one logistics block.
type breakFill struct {
	Activity   store.Activity // the block, as stored (in the room it's scheduled in)
	RoomID     int64          // the stage this span is for
	RoomName   string
	Start, End time.Time
}

// breakFills: for every break and every stage that broke for it, the span
// from that stage's last round before it to its first round after. Only
// stages that resume with the first round anywhere after the break count
// (a side room idle all afternoon didn't "have lunch" until 16:30).
// Logistics scheduled in the break's room between it and that first round
// share the span in proportion to their planned lengths. rows need actual
// times on rounds; ordered by break, then room id.
func breakFills(rows []store.Activity, dayOf func(time.Time) int) []breakFill {
	var out []breakFill
	for _, b := range rows {
		if !breakCodes[b.ActivityCode] {
			continue
		}
		day := dayOf(b.ScheduledStart)
		ran := func(a store.Activity) bool {
			return a.IsRound && a.ActualStart != nil && a.ActualEnd != nil && dayOf(a.ScheduledStart) == day
		}
		var resume *time.Time
		for _, a := range rows {
			if ran(a) && !a.ScheduledStart.Before(b.ScheduledEnd) && (resume == nil || a.ScheduledStart.Before(*resume)) {
				resume = tp(a.ScheduledStart)
			}
		}
		if resume == nil {
			continue
		}

		type span struct {
			name          string
			lo, hi, first *time.Time
		}
		spans := map[int64]*span{}
		for _, a := range rows {
			if !ran(a) {
				continue
			}
			sp := spans[a.RoomID]
			if sp == nil {
				sp = &span{name: a.RoomName}
				spans[a.RoomID] = sp
			}
			if !a.ScheduledEnd.After(b.ScheduledStart) && (sp.lo == nil || a.ActualEnd.After(*sp.lo)) {
				sp.lo = a.ActualEnd
			}
			if !a.ScheduledStart.Before(b.ScheduledEnd) {
				if sp.first == nil || a.ScheduledStart.Before(*sp.first) {
					sp.first = tp(a.ScheduledStart)
				}
				if sp.hi == nil || a.ActualStart.Before(*sp.hi) {
					sp.hi = a.ActualStart
				}
			}
		}

		var block []store.Activity
		var total time.Duration
		for _, a := range rows {
			if !a.IsRound && a.RoomID == b.RoomID &&
				!a.ScheduledStart.Before(b.ScheduledStart) && a.ScheduledStart.Before(*resume) {
				block = append(block, a)
				total += a.ScheduledEnd.Sub(a.ScheduledStart)
			}
		}
		if total <= 0 {
			continue
		}
		sort.Slice(block, func(i, j int) bool { return block[i].ScheduledStart.Before(block[j].ScheduledStart) })

		roomIDs := make([]int64, 0, len(spans))
		for id := range spans {
			roomIDs = append(roomIDs, id)
		}
		sort.Slice(roomIDs, func(i, j int) bool { return roomIDs[i] < roomIDs[j] })
		for _, id := range roomIDs {
			sp := spans[id]
			if sp.lo == nil || sp.hi == nil || !sp.first.Equal(*resume) || !sp.hi.After(*sp.lo) {
				continue
			}
			gap := sp.hi.Sub(*sp.lo)
			t := *sp.lo
			for _, x := range block {
				e := t.Add(time.Duration(float64(gap) * float64(x.ScheduledEnd.Sub(x.ScheduledStart)) / float64(total)))
				out = append(out, breakFill{Activity: x, RoomID: id, RoomName: sp.name, Start: t, End: e})
				t = e
			}
		}
	}
	return out
}
