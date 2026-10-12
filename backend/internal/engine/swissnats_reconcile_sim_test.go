package engine

// More SwissNationals2026 simulations: the TV's assignment list tracking each
// stage, and delegates editing the schedule (Reconcile) at random while
// operators keep mashing buttons.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"testing"
	"time"

	"wcaannounce/internal/wcif"
)

// ---- assignments ----

var shownRole = map[string]string{"competitor": "competitor", "staff-scrambler": "scrambler", "staff-runner": "runner"}

// wcifAssignments: what the display should list for each activity, straight
// from persons[].assignments (judges never).
func wcifAssignments(d map[string]any) map[int64][]string {
	out := map[int64][]string{}
	for _, p := range d["persons"].([]any) {
		pm := p.(map[string]any)
		name, _ := pm["name"].(string)
		asg, _ := pm["assignments"].([]any)
		for _, a := range asg {
			am := a.(map[string]any)
			role, ok := shownRole[am["assignmentCode"].(string)]
			if !ok || name == "" {
				continue
			}
			station := "-"
			if st, ok := am["stationNumber"].(float64); ok {
				station = fmt.Sprint(int(st))
			}
			id := int64(am["activityId"].(float64))
			out[id] = append(out[id], role+"|"+name+"|"+station)
		}
	}
	return out
}

func shownAssignments(a *Assignments) []string {
	var out []string
	if a == nil {
		return out
	}
	for role, list := range map[string][]Assignee{"competitor": a.Competitors, "scrambler": a.Scramblers, "runner": a.Runners} {
		for _, e := range list {
			station := "-"
			if e.Station != nil {
				station = fmt.Sprint(*e.Station)
			}
			out = append(out, role+"|"+e.Name+"|"+station)
		}
	}
	return out
}

// checkAssignments: every room's view lists exactly the WCIF's people for
// its current activity, and nothing (null, not an empty list) otherwise.
// Returns how many rooms showed a non-empty list.
func checkAssignments(t *testing.T, s *fakeStore, want map[int64][]string) int {
	t.Helper()
	ctx := context.Background()
	shown := 0
	for _, room := range snRooms {
		v, err := RoomViewOf(ctx, s, snID, room, 3)
		if err != nil {
			t.Fatal(err)
		}
		if v.Current == nil {
			if v.Assignments != nil {
				t.Fatalf("room %d idle but shows assignments %+v", room, v.Assignments)
			}
			continue
		}
		exp := append([]string(nil), want[v.Current.ActivityID]...)
		got := shownAssignments(v.Assignments)
		if len(exp) == 0 {
			if v.Assignments != nil {
				t.Fatalf("room %d %s has no WCIF assignments but shows %+v", room, v.Current.ActivityCode, v.Assignments)
			}
			continue
		}
		sort.Strings(exp)
		sort.Strings(got)
		if strings.Join(exp, "\n") != strings.Join(got, "\n") {
			t.Fatalf("room %d %s (%d) shows\n%s\nwant\n%s", room, v.Current.ActivityCode, v.Current.ActivityID,
				strings.Join(got, "\n"), strings.Join(exp, "\n"))
		}
		shown++
	}
	return shown
}

// The whole weekend on time and on a late Red: after every click the TV of
// every stage lists exactly who the WCIF puts on its current group.
func TestSNAssignmentsFollowStage(t *testing.T) {
	var d map[string]any
	if err := json.Unmarshal(snRaw(t), &d); err != nil {
		t.Fatal(err)
	}
	want := wcifAssignments(d)
	for _, p := range []profile{{}, {factor: map[int64]float64{red: 1.25, blue: 0.85}}} {
		s := snSeeded(t)
		c := useClock(t, time.Time{})
		shown := 0
		run(t, s, snID, c, plan(t, s, snID, p), hooks{afterStep: func(step) {
			shown += checkAssignments(t, s, want)
		}})
		if len(want) > 0 && shown == 0 {
			t.Fatal("the WCIF has assignments but no stage ever showed any")
		}
		t.Logf("factors %v: %d stage views with a crew list", p.factor, shown)
	}
}

// ---- random schedule edits ----

// schedEditor makes the kind of edits a delegate makes in the WCA schedule
// editor, on a decoded WCIF, keeping it loadable.
type schedEditor struct {
	d      map[string]any
	rng    *rand.Rand
	nextID float64
	stash  []stashed // dropped activities, sometimes put back later
}

type stashed struct {
	act    map[string]any
	room   map[string]any
	parent float64 // 0 for a top-level activity
}

func (e *schedEditor) rooms() []map[string]any {
	var out []map[string]any
	for _, r := range e.d["schedule"].(map[string]any)["venues"].([]any)[0].(map[string]any)["rooms"].([]any) {
		out = append(out, r.(map[string]any))
	}
	return out
}

type topRef struct {
	room map[string]any
	idx  int
}

func (r topRef) act() map[string]any { return r.room["activities"].([]any)[r.idx].(map[string]any) }

func (e *schedEditor) tops(filter func(map[string]any) bool) []topRef {
	var out []topRef
	for _, r := range e.rooms() {
		for i, a := range r["activities"].([]any) {
			if filter == nil || filter(a.(map[string]any)) {
				out = append(out, topRef{r, i})
			}
		}
	}
	return out
}

func kids(a map[string]any) []any { k, _ := a["childActivities"].([]any); return k }

func at(a map[string]any, k string) time.Time {
	v, _ := time.Parse(time.RFC3339, a[k].(string))
	return v
}

func shift(a map[string]any, d time.Duration) {
	a["startTime"] = at(a, "startTime").Add(d).Format(time.RFC3339)
	a["endTime"] = at(a, "endTime").Add(d).Format(time.RFC3339)
	for _, k := range kids(a) {
		shift(k.(map[string]any), d)
	}
}

func (e *schedEditor) id() float64 { e.nextID++; return e.nextID }

func (e *schedEditor) pick(refs []topRef) (topRef, bool) {
	if len(refs) == 0 {
		return topRef{}, false
	}
	return refs[e.rng.Intn(len(refs))], true
}

func removeAt(list []any, i int) []any { return append(append([]any{}, list[:i]...), list[i+1:]...) }

// edit applies one random edit and describes it.
func (e *schedEditor) edit() string {
	rounds := func(a map[string]any) bool { return !strings.HasPrefix(a["activityCode"].(string), "other-") }
	switch n := e.rng.Intn(8); n {
	case 0: // re-time a round (or lunch), groups and all
		r, _ := e.pick(e.tops(nil))
		d := time.Duration(e.rng.Intn(13)-6) * 5 * time.Minute
		shift(r.act(), d)
		return fmt.Sprintf("shift %v %v", r.act()["id"], d)
	case 1: // drop one group of a split round
		r, ok := e.pick(e.tops(func(a map[string]any) bool { return len(kids(a)) > 1 }))
		if !ok {
			return "noop"
		}
		a := r.act()
		i := e.rng.Intn(len(kids(a)))
		g := kids(a)[i].(map[string]any)
		e.stash = append(e.stash, stashed{g, r.room, a["id"].(float64)})
		a["childActivities"] = removeAt(kids(a), i)
		return fmt.Sprintf("drop group %v of %v", g["id"], a["id"])
	case 2: // drop a whole round
		r, ok := e.pick(e.tops(rounds))
		if !ok {
			return "noop"
		}
		a := r.act()
		e.stash = append(e.stash, stashed{a, r.room, 0})
		r.room["activities"] = removeAt(r.room["activities"].([]any), r.idx)
		return fmt.Sprintf("drop round %v", a["id"])
	case 3: // a new round somewhere, with 0-3 groups
		rooms := e.rooms()
		room := rooms[e.rng.Intn(len(rooms))]
		code := []string{"333fm-r1", "333mbf-r1", "clock-r2", "333-r4", "minx-r2"}[e.rng.Intn(5)]
		start := mustTimeNoT(fmt.Sprintf("2026-10-%dT%02d:%02d:00Z", 16+e.rng.Intn(3), 6+e.rng.Intn(10), 5*e.rng.Intn(12)))
		var gs []any
		end := start.Add(30 * time.Minute)
		if n := e.rng.Intn(4); n > 0 {
			end = start
			for g := 1; g <= n; g++ {
				gEnd := end.Add(time.Duration(10+e.rng.Intn(3)*5) * time.Minute)
				gs = append(gs, activity(e.id(), fmt.Sprintf("%s-g%d", code, g), end, gEnd, nil))
				end = gEnd
			}
		}
		a := activity(e.id(), code, start, end, gs)
		room["activities"] = append(room["activities"].([]any), a)
		return fmt.Sprintf("add round %v %s in %v with %d groups", a["id"], code, room["id"], len(gs))
	case 4: // one more group at the end of a split round
		r, ok := e.pick(e.tops(func(a map[string]any) bool { return len(kids(a)) > 0 }))
		if !ok {
			return "noop"
		}
		a := r.act()
		last := kids(a)[len(kids(a))-1].(map[string]any)
		g := activity(e.id(), fmt.Sprintf("%s-g%d", a["activityCode"], len(kids(a))+1),
			at(last, "endTime"), at(last, "endTime").Add(15*time.Minute), nil)
		a["childActivities"] = append(kids(a), g)
		a["endTime"] = g["endTime"]
		return fmt.Sprintf("add group %v to %v", g["id"], a["id"])
	case 5: // a round changes stage, even one that's running
		rooms := e.rooms()
		r, ok := e.pick(e.tops(rounds))
		if !ok {
			return "noop"
		}
		to := rooms[e.rng.Intn(len(rooms))]
		if to["id"] == r.room["id"] {
			return "noop"
		}
		a := r.act()
		r.room["activities"] = removeAt(r.room["activities"].([]any), r.idx)
		to["activities"] = append(to["activities"].([]any), a)
		return fmt.Sprintf("move %v from room %v to %v", a["id"], r.room["id"], to["id"])
	case 6: // put back something dropped earlier
		if len(e.stash) == 0 {
			return "noop"
		}
		i := e.rng.Intn(len(e.stash))
		st := e.stash[i]
		e.stash = removeAt2(e.stash, i)
		if st.parent == 0 {
			st.room["activities"] = append(st.room["activities"].([]any), st.act)
			return fmt.Sprintf("restore round %v", st.act["id"])
		}
		for _, r := range e.tops(nil) {
			if a := r.act(); a["id"] == st.parent {
				a["childActivities"] = append(kids(a), st.act)
				return fmt.Sprintf("restore group %v into %v", st.act["id"], st.parent)
			}
		}
		return fmt.Sprintf("restore group %v: parent gone", st.act["id"])
	default: // swap two rounds' slots on one stage
		refs := e.tops(rounds)
		x, ok1 := e.pick(refs)
		y, ok2 := e.pick(refs)
		if !ok1 || !ok2 || x.room["id"] != y.room["id"] || x.idx == y.idx {
			return "noop"
		}
		a, b := x.act(), y.act()
		d := at(b, "startTime").Sub(at(a, "startTime"))
		shift(a, d)
		shift(b, -d)
		return fmt.Sprintf("swap %v and %v", a["id"], b["id"])
	}
}

func removeAt2(list []stashed, i int) []stashed {
	return append(append([]stashed{}, list[:i]...), list[i+1:]...)
}

func activity(id float64, code string, start, end time.Time, groups []any) map[string]any {
	if groups == nil {
		groups = []any{}
	}
	return map[string]any{
		"id": id, "name": code, "activityCode": code,
		"startTime": start.Format(time.RFC3339), "endTime": end.Format(time.RFC3339),
		"childActivities": groups, "extensions": []any{},
	}
}

func mustTimeNoT(s string) time.Time {
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return v
}

func (e *schedEditor) ingest(t *testing.T) *wcif.Ingested {
	t.Helper()
	raw, err := json.Marshal(e.d)
	if err != nil {
		t.Fatal(err)
	}
	ing, err := wcif.Load(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("wcif.Load of an edited schedule: %v", err)
	}
	return ing
}

// checkReconciled: the store holds exactly the new schedule (same times, same
// rooms except that whatever already started stays where it ran), plus every
// activity that already ran and left it, kept out of schedule with its
// actual times untouched.
func checkReconciled(t *testing.T, s *fakeStore, ing *wcif.Ingested, before map[int64]times, oldRooms map[int64]int64, res *ReconcileResult) {
	t.Helper()
	ctx := context.Background()
	assertTimesKept(t, s, before)
	leaves := map[int64]bool{}
	for _, r := range ing.Rooms {
		for _, a := range r.Activities {
			leaves[a.ID] = true
			got, _ := s.ActivityByID(ctx, snID, a.ID)
			if got == nil || !s.inScheduleOf(snID, a.ID) {
				t.Fatalf("scheduled %d (%s) missing or out of schedule: %+v", a.ID, a.ActivityCode, got)
			}
			wantRoom := r.RoomID
			if got.Status != "pending" {
				wantRoom = oldRooms[a.ID]
			}
			if got.RoomID != wantRoom || !got.ScheduledStart.Equal(a.StartUTC) || !got.ScheduledEnd.Equal(a.EndUTC) {
				t.Fatalf("%d (%s) is room %d %s-%s, schedule says room %d %s-%s", a.ID, a.ActivityCode,
					got.RoomID, got.ScheduledStart, got.ScheduledEnd, r.RoomID, a.StartUTC, a.EndUTC)
			}
		}
	}
	gone := 0
	for id := range oldRooms {
		if !leaves[id] {
			gone++
		}
	}
	all, _ := s.AllActivities(ctx, snID)
	for _, a := range all {
		if leaves[a.ID] {
			continue
		}
		if a.Status == "pending" || s.inScheduleOf(snID, a.ID) {
			t.Fatalf("%d (%s) left the schedule but is %s, in_schedule=%v", a.ID, a.ActivityCode, a.Status, s.inScheduleOf(snID, a.ID))
		}
	}
	if res.Added+res.Updated != len(leaves) || res.Removed+res.Orphaned != gone {
		t.Fatalf("reconcile result %+v for %d scheduled, %d gone", res, len(leaves), gone)
	}
}

// Operators mashing buttons (as in TestSNRandomOperators) while delegates
// keep editing the schedule and re-syncing: re-times, dropped and restored
// groups and rounds, new rounds, rounds moved between stages, swapped slots,
// including the round a stage is running right now. After every reconcile
// the store must match the new schedule without losing any actual time, and
// every stage's TV must list the right people.
func TestSNRandomReconcile(t *testing.T) {
	sessions, clicks := simSessions(t, 5)
	ctx := context.Background()
	for seed := simSeedStart(); seed < simSeedStart()+sessions; seed++ {
		rng := rand.New(rand.NewSource(int64(seed)))
		var d map[string]any
		if err := json.Unmarshal(snRaw(t), &d); err != nil {
			t.Fatal(err)
		}
		s := snSeeded(t)
		ed := &schedEditor{d: d, rng: rng, nextID: 100000}
		want := wcifAssignments(d)
		c := useClock(t, mustTime(t, "2026-10-16T06:00:00Z"))
		var trail []string
		for i := 0; i < clicks; i++ {
			if rng.Intn(10) != 0 {
				randomClick(t, rng, s, c, seed, i, &trail)
				withTrail(t, seed, trail, func() {
					checkState(t, s, snID)
					checkAssignments(t, s, want)
				})
				continue
			}
			var edits []string
			for n := 1 + rng.Intn(3); n > 0; n-- {
				edits = append(edits, ed.edit())
			}
			ing := ed.ingest(t)
			before := doneTimes(t, s)
			all, _ := s.AllActivities(ctx, snID)
			oldRooms := map[int64]int64{}
			for _, a := range all {
				oldRooms[a.ID] = a.RoomID
			}
			res, err := Reconcile(ctx, s, snID, ing, "")
			trail = append(trail, fmt.Sprintf("reconcile[%s]=%v %+v", strings.Join(edits, "; "), err, res))
			withTrail(t, seed, trail, func() {
				if err != nil {
					t.Fatalf("seed %d click %d: reconcile: %v", seed, i, err)
				}
				checkReconciled(t, s, ing, before, oldRooms, res)
				checkInvariants(t, s, snID)
				checkAssignments(t, s, want)
			})
		}
	}
}

// ---- regressions found by TestSNRandomReconcile ----

func morningSeeded(t *testing.T, until string) (*fakeStore, *simClock) {
	t.Helper()
	s := snSeeded(t)
	c := useClock(t, time.Time{})
	var steps []step
	for _, st := range plan(t, s, snID, profile{}) {
		if st.at.Before(mustTime(t, until)) {
			steps = append(steps, st)
		}
	}
	run(t, s, snID, c, steps, hooks{})
	return s, c
}

// The delegate moves Red's skewb-r1 to Blue while both stages are running
// their skewb group: what already started stays where it ran (no second
// current activity on Blue, Red not left idle), the rest moves.
func TestSNReconcileMovesRunningRound(t *testing.T) {
	s, c := morningSeeded(t, "2026-10-16T07:20:00Z")
	ctx := context.Background()
	rc, _ := s.CurrentActivity(ctx, snID, red)
	bc, _ := s.CurrentActivity(ctx, snID, blue)
	if rc == nil || bc == nil || *rc.RoundCode != "skewb-r1" {
		t.Fatalf("want both stages running skewb, got %+v / %+v", rc, bc)
	}
	var moved []float64
	ing := snIngest(t, func(d map[string]any) {
		from, a := wcifRound(t, d, red, "skewb-r1")
		to, _ := wcifRound(t, d, blue, "skewb-r1")
		var keep []any
		for _, x := range from["activities"].([]any) {
			if x.(map[string]any)["id"] != a["id"] {
				keep = append(keep, x)
			}
		}
		from["activities"] = keep
		to["activities"] = append(to["activities"].([]any), a)
		for _, g := range kids(a) {
			moved = append(moved, g.(map[string]any)["id"].(float64))
		}
	})
	if _, err := Reconcile(ctx, s, snID, ing, ""); err != nil {
		t.Fatal(err)
	}
	checkInvariants(t, s, snID)
	for room, want := range map[int64]int64{red: rc.ID, blue: bc.ID} {
		if cur, _ := s.CurrentActivity(ctx, snID, room); cur == nil || cur.ID != want {
			t.Fatalf("room %d should still run %d, runs %+v", room, want, cur)
		}
	}
	for _, id := range moved {
		a, _ := s.ActivityByID(ctx, snID, int64(id))
		if want := map[bool]int64{true: red, false: blue}[a.Status != "pending"]; a.RoomID != want {
			t.Fatalf("%s (%s) is on room %d, want %d", a.ActivityCode, a.Status, a.RoomID, want)
		}
	}
	for _, room := range snRooms { // run every stage to the end of its schedule
		for {
			c.t = c.t.Add(10 * time.Minute)
			_, err := Advance(ctx, s, snID, room, expectedOf(t, s, snID, room))
			if errors.Is(err, ErrNoNextActivity) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if _, err := Finish(ctx, s, snID, room, expectedOf(t, s, snID, room)); err != nil {
			t.Fatal(err)
		}
	}
	checkInvariants(t, s, snID)
	if rep, _ := ScheduleReport(ctx, s, snID, now()); !rep.Complete {
		t.Fatalf("report incomplete: %+v", rep.Overall)
	}
}

// A group advanced into by mistake and reverted, then deleted from the
// schedule: its advance/revert stay in the operator log.
func TestSNLogKeepsDeletedActivity(t *testing.T) {
	s, _ := morningSeeded(t, "2026-10-16T07:20:00Z")
	ctx := context.Background()
	if _, err := Advance(ctx, s, snID, red, expectedOf(t, s, snID, red)); err != nil {
		t.Fatal(err)
	}
	oops, _ := s.CurrentActivity(ctx, snID, red)
	if _, err := Revert(ctx, s, snID, red, expectedOf(t, s, snID, red)); err != nil {
		t.Fatal(err)
	}
	ing := snIngest(t, func(d map[string]any) {
		for _, r := range (&schedEditor{d: d}).tops(nil) {
			a := r.act()
			if a["id"].(float64) == float64(oops.ID) {
				r.room["activities"] = removeAt(r.room["activities"].([]any), r.idx)
				return
			}
			for i, g := range kids(a) {
				if g.(map[string]any)["id"].(float64) == float64(oops.ID) {
					a["childActivities"] = removeAt(kids(a), i)
					return
				}
			}
		}
		t.Fatalf("activity %d not in the WCIF", oops.ID)
	})
	res, err := Reconcile(ctx, s, snID, ing, "")
	if err != nil || res.Removed != 1 {
		t.Fatalf("reconcile %+v, %v", res, err)
	}
	log, err := LogCSV(ctx, s, snID)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(log, oops.ActivityCode+","); n != 2 {
		t.Fatalf("want the advance and revert of the deleted %s in the log, found %d:\n%s", oops.ActivityCode, n, log)
	}
}
