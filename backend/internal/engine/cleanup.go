package engine

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"wcaannounce/internal/store"
)

// Post-competition cleanup: spot recorded times that can't be what really
// happened (an operator who forgot to advance, advanced early to show the
// next item, or left a round running over lunch) and propose corrected
// times. Purely advisory: nothing is written here. The organizer applies a
// suggestion through AdjustTimes like any manual correction, so it lands in
// the operator log as "adjust" and the original clicks stay on record.
//
// Every rule works on a working copy, in a fixed order, and later rules see
// earlier corrections (an early-advanced round fixed first can then serve as
// the reference for its sibling stage).

const (
	ConfidenceHigh = "high" // safe to bulk-apply
	ConfidenceLow  = "low"  // a plausible guess, check it
)

type CleanupIssue struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

// CleanupSuggestion is one activity's findings. Suggested* are nil when the
// issue needs a human (there's no sensible automatic correction).
type CleanupSuggestion struct {
	ActivityID       int64          `json:"activity_id"`
	Room             string         `json:"room"`
	ActivityCode     string         `json:"activity_code"`
	Name             string         `json:"name"`
	IsRound          bool           `json:"is_round"`
	DayNumber        int            `json:"day_number"`
	ScheduledStartHM string         `json:"scheduled_start_hm"`
	ScheduledEndHM   string         `json:"scheduled_end_hm"`
	Issues           []CleanupIssue `json:"issues"`
	Confidence       string         `json:"confidence"` // "" for review-only
	// Batch: suggestions sharing one only make sense together (a whole
	// round's groups re-timed at once): apply/resolve/reopen them as one.
	Batch string `json:"batch,omitempty"`
	// ResolvedAt: when it was marked resolved (only in Cleanup.Resolved).
	ResolvedAt        *string `json:"resolved_at,omitempty"`
	ResolvedAtHM      *string `json:"resolved_at_hm,omitempty"`
	ActualStartUTC    *string `json:"actual_start_utc"`
	ActualEndUTC      *string `json:"actual_end_utc"`
	ActualStartHM     *string `json:"actual_start_hm"`
	ActualEndHM       *string `json:"actual_end_hm"`
	SuggestedStartUTC *string `json:"suggested_start_utc"`
	SuggestedEndUTC   *string `json:"suggested_end_utc"`
	SuggestedStartHM  *string `json:"suggested_start_hm"`
	SuggestedEndHM    *string `json:"suggested_end_hm"`
}

type Cleanup struct {
	CompetitionID string              `json:"competition_id"`
	Timezone      string              `json:"timezone"`
	Suggestions   []CleanupSuggestion `json:"suggestions"`
	// Resolved: activities someone marked resolved, with what the rules
	// would still say about them (issues may be empty if nothing does any
	// more). Never carry suggested times; reopen one to get them back.
	Resolved []CleanupSuggestion `json:"resolved"`
}

// cw is one activity's working copy.
type cw struct {
	a                  store.Activity
	origStart, origEnd *time.Time
	start, end         *time.Time
	issues             []CleanupIssue
	low                bool
	batch              string
}

func (w *cw) ran() bool          { return w.a.IsRound && w.start != nil && w.end != nil }
func (w *cw) dur() time.Duration { return w.end.Sub(*w.start) }
func (w *cw) planned() time.Duration {
	return w.a.ScheduledEnd.Sub(w.a.ScheduledStart)
}

// short: clicked through in seconds, far too fast for a real round/group.
func (w *cw) short() bool {
	d := w.dur()
	return d >= 0 && d < max(time.Minute, w.planned()/10)
}

func (w *cw) note(kind, format string, args ...any) {
	w.issues = append(w.issues, CleanupIssue{Kind: kind, Message: fmt.Sprintf(format, args...)})
}

// sameInstant: two clicks recorded by the same action (Advance closes one
// item and opens the next with one timestamp; a manual adjust may differ by
// sub-second rounding).
func sameInstant(a, b *time.Time) bool {
	return a != nil && b != nil && math.Abs(a.Sub(*b).Seconds()) < 2
}

var attemptCode = regexp.MustCompile(`-a\d+$`)

func CleanupSuggestions(ctx context.Context, s store.Store, compID string) (*Cleanup, error) {
	comp, err := s.GetCompetition(ctx, compID)
	if err != nil {
		return nil, err
	}
	tz := ""
	if comp != nil {
		tz = comp.Timezone
	}
	loc := loadLoc(tz)
	rows, err := s.AllActivities(ctx, compID)
	if err != nil {
		return nil, err
	}
	dayOf := dayIndexer(rows, loc)
	// Activities whose times someone already corrected by hand: their
	// duration is a human decision now, not something to second-guess. And
	// ones marked resolved: looked at, kept as they are, listed apart. The
	// log is chronological, so the latest resolve/unresolve wins.
	logRows, err := s.OperatorLog(ctx, compID)
	if err != nil {
		return nil, err
	}
	adjusted, resolvedAt := map[int64]bool{}, map[int64]time.Time{}
	for _, e := range logRows {
		switch e.Action {
		case "adjust":
			adjusted[e.ActivityID] = true
		case "resolve":
			resolvedAt[e.ActivityID] = e.OccurredAt
		case "unresolve":
			delete(resolvedAt, e.ActivityID)
		}
	}
	notes, err := s.ActivityNotes(ctx, compID)
	if err != nil {
		return nil, err
	}
	clock := func(t *time.Time) string { return t.In(loc).Format("15:04") }
	mins := func(d time.Duration) int { return int(math.Round(d.Minutes())) }

	ws := make([]*cw, len(rows))
	for i, a := range rows {
		w := &cw{a: a, origStart: a.ActualStart, origEnd: a.ActualEnd}
		if a.ActualStart != nil {
			w.start = new(*a.ActualStart)
		}
		if a.ActualEnd != nil {
			w.end = new(*a.ActualEnd)
		}
		ws[i] = w
	}

	// Per room, the rounds that ran, in the order they were clicked.
	byRoom := map[int64][]*cw{}
	for _, w := range ws {
		if w.ran() {
			byRoom[w.a.RoomID] = append(byRoom[w.a.RoomID], w)
		}
	}
	var seqs [][]*cw
	for _, seq := range byRoom {
		sort.SliceStable(seq, func(i, j int) bool {
			if !seq[i].origStart.Equal(*seq[j].origStart) {
				return seq[i].origStart.Before(*seq[j].origStart)
			}
			return seq[i].a.ScheduledStart.Before(seq[j].a.ScheduledStart)
		})
		seqs = append(seqs, seq)
	}
	sort.Slice(seqs, func(i, j int) bool { return seqs[i][0].a.RoomID < seqs[j][0].a.RoomID })
	pairs := func(fn func(p, w *cw)) {
		for _, seq := range seqs {
			for i := 1; i < len(seq); i++ {
				fn(seq[i-1], seq[i])
			}
		}
	}

	// The same round's parallel group on another stage, same scheduled slot.
	sibling := func(w *cw, ok func(*cw) bool) *cw {
		for _, b := range ws {
			if b != w && b.ran() && b.a.RoundCode != nil && w.a.RoundCode != nil &&
				*b.a.RoundCode == *w.a.RoundCode && b.a.RoomID != w.a.RoomID &&
				b.a.ScheduledStart.Equal(w.a.ScheduledStart) && ok(b) {
				return b
			}
		}
		return nil
	}
	clean := func(b *cw) bool { return len(b.issues) == 0 }

	// 1. Overlap: a stage can't start its next item before the previous ended.
	// Trust the later start (usually the one already corrected by hand).
	pairs(func(p, w *cw) {
		if gap := p.end.Sub(*w.start); gap > 0 {
			p.note("overlap", "ended %s after the next item (%s) had started; end set to its start",
				fmtGap(gap), w.a.ActivityCode)
			p.end = new(*w.start)
		}
	})

	// 2. A countdown started well after the recorded start: the round was
	// advanced to early, the timer is when it really began.
	for _, w := range ws {
		t := w.a.TimerStartedAt
		if w.ran() && t != nil && t.Sub(*w.start) >= 3*time.Minute && t.Before(*w.end) {
			w.note("timer", "timer started at %s, but the advance was recorded at %s; start moved to the timer",
				clock(t), clock(w.start))
			w.start = new(*t)
		}
	}

	// 3. Advanced straight to the next item way before its slot, usually to
	// show it as "up next" on the TV.
	pairs(func(p, w *cw) {
		early := w.a.ScheduledStart.Sub(*w.start)
		if early <= 30*time.Minute || !sameInstant(w.origStart, p.origEnd) {
			return
		}
		ref := sibling(w, func(b *cw) bool { return w.a.ScheduledStart.Sub(*b.start) < 30*time.Minute && !b.short() })
		to, from := w.a.ScheduledStart, "its scheduled start"
		if ref != nil {
			to, from = *ref.start, "the start on "+ref.a.RoomName
			w.low = w.low || ref.low || !clean(ref)
		} else {
			w.low = true
		}
		if !to.Before(*w.end) {
			return // ended before its slot even began: nothing sensible to move (rule 7 flags it)
		}
		w.note("early_advance", "started %d min before its slot, the moment %s ended (advanced early to show it as next); start set to %s",
			mins(early), p.a.ActivityCode, from)
		w.start = new(to)
	})

	var breaks []*cw
	byID := map[int64]*cw{}
	for _, w := range ws {
		byID[w.a.ID] = w
		if breakCodes[w.a.ActivityCode] {
			breaks = append(breaks, w)
		}
	}

	// 4. Left running across a break: the next click came after lunch.
	for _, w := range ws {
		if !w.ran() {
			continue
		}
		for _, b := range breaks {
			bl := b.planned()
			mid := b.a.ScheduledStart.Add(bl / 2)
			if !w.start.Before(mid) || !w.end.After(mid) || w.dur() <= w.planned()+bl/2 {
				continue
			}
			ref := sibling(w, func(x *cw) bool { return x.dur() < x.planned()+bl/2 })
			if !w.a.ScheduledEnd.After(b.a.ScheduledStart) {
				to, from := w.start.Add(w.planned()), "start + planned duration"
				if ref != nil {
					to, from = *ref.end, "the end on "+ref.a.RoomName
				} else {
					w.low = true
				}
				w.note("over_break", "left running through %s (ended %s); end set to %s", b.a.Name, clock(w.end), from)
				w.end = new(to)
			} else {
				to, from := w.end.Add(-w.planned()), "end − planned duration"
				if ref != nil {
					to, from = *ref.start, "the start on "+ref.a.RoomName
				} else {
					w.low = true
				}
				w.note("over_break", "started before %s (at %s); start set to %s", b.a.Name, clock(w.start), from)
				w.start = new(to)
			}
			break
		}
	}

	// 5. Forgot to advance, then clicked twice: one item runs far over and
	// the next lasts seconds. Split the pair's real span by planned lengths.
	pairs(func(p, w *cw) {
		if !w.short() || !sameInstant(w.origStart, p.origEnd) || float64(p.dur()) <= 1.4*float64(p.planned()) {
			return
		}
		lo, hi := *p.start, *w.end
		cut := lo.Add(time.Duration(float64(hi.Sub(lo)) * float64(p.planned()) / float64(p.planned()+w.planned())))
		msg := "advance clicked late, then skipped through: %s ran %d min (planned %d) and %s %s; split %s–%s by planned durations at %s"
		args := []any{p.a.ActivityCode, mins(p.dur()), mins(p.planned()), w.a.ActivityCode, fmtGap(w.dur()), clock(&lo), clock(&hi), clock(&cut)}
		p.note("late_click", msg, args...)
		w.note("late_click", msg, args...)
		p.end, w.start = new(cut), new(cut)
	})

	// 6. Still only seconds long: take the parallel stage's start, else
	// assume it ended at the click and lasted as planned.
	for _, w := range ws {
		if !w.ran() || !w.short() {
			continue
		}
		to, from := w.end.Add(-w.planned()), "end − planned duration"
		if ref := sibling(w, func(b *cw) bool { return !b.short() }); ref != nil {
			to, from = *ref.start, "the start on "+ref.a.RoomName
		}
		if !to.Before(*w.end) {
			continue
		}
		w.note("clicked_through", "lasted only %s (clicked through); start set to %s", fmtGap(w.dur()), from)
		w.low = true
		w.start = new(to)
	}

	// 7. A round's last group ran far over while its others didn't: the
	// group-to-group clicks may have drifted late and piled the delay onto
	// the one clicked promptly. Keep the round's span on this stage (its
	// first start and last end are clicked at visible moments) and move only
	// the boundaries inside it: onto an independent parallel stage's group
	// starts when it has them (a split round's groups start together), else
	// by planned lengths. One guess for the whole round across stages (a
	// batch); it may well have really happened, which is what resolved + a
	// note are for.
	//
	// A parallel stage only counts as evidence when it was clicked on its
	// own: one operator often drives both stages, clicking them seconds
	// apart, and a mirror says nothing new. Mirrored stages are smoothed
	// alongside, in the same batch.
	type roundKey struct {
		room int64
		code string
	}
	rounds := map[roundKey][]*cw{}
	var keys []roundKey
	for _, w := range ws {
		if !w.ran() || w.a.GroupNumber == nil || w.a.RoundCode == nil {
			continue
		}
		k := roundKey{w.a.RoomID, *w.a.RoundCode}
		if rounds[k] == nil {
			keys = append(keys, k)
		}
		rounds[k] = append(rounds[k], w)
	}
	for _, gs := range rounds {
		sort.Slice(gs, func(i, j int) bool { return gs[i].start.Before(*gs[j].start) })
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].room != keys[j].room {
			return keys[i].room < keys[j].room
		}
		return keys[i].code < keys[j].code
	})
	over := func(w *cw) time.Duration { return w.dur() - w.planned() }
	near := func(a, b time.Time) bool { return math.Abs(a.Sub(b).Seconds()) < 10 }
	// mirrored: every group boundary clicked within seconds of the other's
	mirrored := func(a, b []*cw) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if !near(*a[i].start, *b[i].start) || !near(*a[i].end, *b[i].end) {
				return false
			}
		}
		return true
	}
	// someone already decided how long the last group took (adjusted it,
	// e.g. by applying this very suggestion, or explained it in a note):
	// leave the round alone. Earlier groups adjusted by other fixes are fine
	// to re-smooth: the round's outer span is kept either way.
	settled := func(gs []*cw) bool {
		last := gs[len(gs)-1]
		return adjusted[last.a.ID] || notes[last.a.ID].Note != ""
	}
	smoothed := map[roundKey]bool{}
	for _, k := range keys {
		gs := rounds[k]
		n := len(gs)
		last := gs[n-1]
		if n < 2 || smoothed[k] || settled(gs) {
			continue
		}
		contiguous := true
		for i := 1; i < n; i++ {
			contiguous = contiguous && sameInstant(gs[i].start, gs[i-1].end)
		}
		others := make([]time.Duration, 0, n-1)
		for _, w := range gs[:n-1] {
			others = append(others, over(w))
		}
		slices.Sort(others)
		typical := max(others[len(others)/2], 0)
		lastOver := over(last)
		if !contiguous || lastOver < 15*time.Minute || lastOver < 3*typical {
			continue
		}

		group := []roundKey{k} // this stage + the ones mirroring it
		var ref []*cw          // an independent stage's groups, aligned with ours
		realDelay := false
		for _, k2 := range keys {
			g2 := rounds[k2]
			if k2.code != k.code || k2 == k {
				continue
			}
			if mirrored(gs, g2) {
				if !settled(g2) {
					group = append(group, k2)
				}
				continue
			}
			// an independent stage whose last group also ran long: real delay
			if over(g2[len(g2)-1]) >= 15*time.Minute {
				realDelay = true
			}
			if ref == nil && len(g2) == n {
				ok := true
				for i := 1; i < n; i++ {
					b := *g2[i].start
					ok = ok && g2[i].a.ScheduledStart.Equal(gs[i].a.ScheduledStart) &&
						b.After(*g2[i-1].start) && b.After(*gs[0].start) && b.Before(*last.end)
				}
				if ok {
					ref = g2
				}
			}
		}
		if realDelay {
			continue
		}

		batch := "round:" + k.code
		for _, gk := range group {
			g := rounds[gk]
			bounds := make([]time.Time, n+1)
			bounds[0], bounds[n] = *g[0].start, *g[n-1].end
			how := "by planned lengths"
			if ref != nil {
				for i := 1; i < n; i++ {
					bounds[i] = *ref[i].start
				}
				how = "onto " + ref[0].a.RoomName + "'s group starts"
			} else {
				var total, acc time.Duration
				for _, w := range g {
					total += w.planned()
				}
				span := bounds[n].Sub(bounds[0])
				for i := 1; i < n; i++ {
					acc += g[i-1].planned()
					bounds[i] = bounds[0].Add(time.Duration(float64(span) * float64(acc) / float64(total)))
				}
			}
			also := ""
			if len(group) > 1 {
				also = " (stages clicked together are smoothed together)"
			}
			for _, w := range g {
				w.note("round_overrun", "%s ran %d min over (other groups typically %+d): late group-to-group clicks may have piled the delay onto it. "+
					"Spread over the round's %s–%s %s%s; if it really happened, mark resolved and add a note",
					g[n-1].a.ActivityCode, mins(over(g[n-1])), mins(typical), clock(&bounds[0]), clock(&bounds[n]), how, also)
			}
			for i, w := range g {
				w.start, w.end = new(bounds[i]), new(bounds[i+1])
				w.low, w.batch = true, batch
			}
			smoothed[gk] = true
		}
	}

	// review: flagged for a human, no suggested times
	review := map[*cw]bool{}

	// 8. A split round's parallel groups started more than desyncThreshold
	// apart (on the times as corrected above, so an early advance already
	// re-aligned isn't flagged). Regulations want them simultaneous, but the
	// clicks can't say which stage is right: a late click (adjust that
	// stage's start) or a real incident (resolve it, with a note for the
	// delegate report). Review-only, one batch per slot. Skipped while a
	// member still has another issue: fix that first, this re-evaluates.
	{
		cur := make([]store.Activity, 0, len(ws))
		byAct := map[int64]*cw{}
		for _, w := range ws {
			if w.ran() {
				a := w.a
				a.ActualStart, a.ActualEnd = w.start, w.end
				cur = append(cur, a)
				byAct[a.ID] = w
			}
		}
	slots:
		for _, sl := range desyncSlots(cur) {
			for _, a := range sl.Acts {
				if len(byAct[a.ID].issues) > 0 {
					continue slots
				}
			}
			var starts strings.Builder
			for i, a := range sl.Acts {
				if i > 0 {
					starts.WriteString(", ")
				}
				starts.WriteString(a.RoomName)
				starts.WriteString(" ")
				starts.WriteString(clock(a.ActualStart))
			}
			batch := fmt.Sprintf("slot:%s:%d", sl.RoundCode, sl.ScheduledStart.Unix())
			for _, a := range sl.Acts {
				w := byAct[a.ID]
				w.note("desync", "parallel groups started %s apart (%s): a split round's groups must start together. "+
					"If a stage clicked late, adjust its start; if it really happened, mark resolved with a note for the delegate report",
					fmtGap(sl.Spread), starts.String())
				review[w], w.batch = true, batch
			}
		}
	}

	// 9. Fixed-length attempts (FMC, MBLD) can't be much shorter than planned.
	for _, w := range ws {
		if w.ran() && !adjusted[w.a.ID] && attemptCode.MatchString(w.a.ActivityCode) && float64(w.dur()) < 0.75*float64(w.planned()) {
			w.note("impossible", "%d min for a fixed-length attempt planned at %d min: check by hand", mins(w.dur()), mins(w.planned()))
			review[w] = true
		}
	}

	// 10. Far over plan with nothing above explaining it: maybe real, maybe a
	// late click. Only a human knows, unless one already adjusted it.
	for _, w := range ws {
		if !w.ran() || len(w.issues) > 0 || adjusted[w.a.ID] {
			continue
		}
		over := w.dur() - w.planned()
		if w.dur() > 2*w.planned() || over > 30*time.Minute {
			w.note("overlong", "took %d min, planned %d (+%d): real delay, or the next click came late?",
				mins(w.dur()), mins(w.planned()), mins(over))
			review[w] = true
		}
	}

	// 11. Breaks get real times, from the gap between rounds around them
	// (breakFills, on the corrected times above). A break is stored in one
	// room: time it by that stage, or by the first stage that broke for it
	// if its own room had no rounds around it.
	snap := make([]store.Activity, len(ws))
	for i, w := range ws {
		snap[i] = w.a
		snap[i].ActualStart, snap[i].ActualEnd = w.start, w.end
	}
	chosen := map[int64]breakFill{}
	var order []int64
	for _, f := range breakFills(snap, dayOf) {
		prev, seen := chosen[f.Activity.ID]
		if !seen {
			order = append(order, f.Activity.ID)
		}
		if !seen || (f.RoomID == f.Activity.RoomID && prev.RoomID != f.Activity.RoomID) {
			chosen[f.Activity.ID] = f
		}
	}
	for _, id := range order {
		f, w := chosen[id], byID[id]
		if w.origStart != nil || w.origEnd != nil {
			continue // already recorded by hand
		}
		w.start, w.end = new(f.Start), new(f.End)
		w.note("break", "never clicked; timed from the gap between rounds on %s: %s–%s, %d min (planned %d)",
			f.RoomName, clock(w.start), clock(w.end), mins(f.End.Sub(f.Start)), mins(w.planned()))
	}

	// A batch is resolved as a whole: one resolved member resolves all, so
	// applying it can never re-time half a round.
	batchResolved := map[string]time.Time{}
	for _, w := range ws {
		if at, ok := resolvedAt[w.a.ID]; ok && w.batch != "" {
			batchResolved[w.batch] = at
		}
	}
	out, done := []CleanupSuggestion{}, []CleanupSuggestion{}
	for _, w := range ws {
		at, isResolved := resolvedAt[w.a.ID]
		if bat, ok := batchResolved[w.batch]; ok && w.batch != "" {
			at, isResolved = bat, true
		}
		if len(w.issues) == 0 && !isResolved {
			continue
		}
		sg := CleanupSuggestion{
			ActivityID: w.a.ID, Room: w.a.RoomName, ActivityCode: w.a.ActivityCode, Name: w.a.Name,
			IsRound: w.a.IsRound, DayNumber: dayOf(w.a.ScheduledStart),
			ScheduledStartHM: w.a.ScheduledStart.In(loc).Format("15:04"),
			ScheduledEndHM:   w.a.ScheduledEnd.In(loc).Format("15:04"),
			Issues:           w.issues,
			Batch:            w.batch,
			ActualStartUTC:   isop(w.origStart), ActualEndUTC: isop(w.origEnd),
			ActualStartHM: hm(w.origStart, loc), ActualEndHM: hm(w.origEnd, loc),
		}
		if sg.Issues == nil {
			sg.Issues = []CleanupIssue{}
		}
		if isResolved {
			sg.ResolvedAt, sg.ResolvedAtHM = isop(&at), hm(&at, loc)
			done = append(done, sg)
			continue
		}
		if !review[w] && (!timeEq(w.start, w.origStart) || !timeEq(w.end, w.origEnd)) {
			sg.Confidence = ConfidenceHigh
			if w.low {
				sg.Confidence = ConfidenceLow
			}
			sg.SuggestedStartUTC, sg.SuggestedEndUTC = isop(w.start), isop(w.end)
			sg.SuggestedStartHM, sg.SuggestedEndHM = hm(w.start, loc), hm(w.end, loc)
		}
		out = append(out, sg)
	}
	for _, list := range [][]CleanupSuggestion{out, done} {
		sort.SliceStable(list, func(i, j int) bool {
			a, b := list[i], list[j]
			if a.DayNumber != b.DayNumber {
				return a.DayNumber < b.DayNumber
			}
			if a.ScheduledStartHM != b.ScheduledStartHM {
				return a.ScheduledStartHM < b.ScheduledStartHM
			}
			return a.Room < b.Room
		})
	}
	return &Cleanup{CompetitionID: compID, Timezone: tz, Suggestions: out, Resolved: done}, nil
}

// ResolveCleanup marks a flagged activity as looked at: its recorded times
// stay as they are and it moves to the cleanup's resolved list. Logged as
// "resolve" (when), like an adjust.
func ResolveCleanup(ctx context.Context, s store.Store, compID string, id int64) error {
	return logCleanupAction(ctx, s, compID, id, "resolve")
}

// UnresolveCleanup reopens a resolved activity: the rules flag it again.
func UnresolveCleanup(ctx context.Context, s store.Store, compID string, id int64) error {
	return logCleanupAction(ctx, s, compID, id, "unresolve")
}

func logCleanupAction(ctx context.Context, s store.Store, compID string, id int64, action string) error {
	return s.WithTx(ctx, func(tx store.Store) error {
		a, err := tx.ActivityByID(ctx, compID, id)
		if err != nil {
			return err
		}
		if a == nil {
			return fmt.Errorf("%w: %d", ErrActivityNotFound, id)
		}
		return tx.AddAnnouncement(ctx, compID, a.RoomID, id, action, now())
	})
}

func timeEq(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

// fmtGap: "<1s" / "8s" / "10 min".
func fmtGap(d time.Duration) string {
	if d < time.Second {
		return "<1s"
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%d min", int(math.Round(d.Minutes())))
}
