package engine

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"wcaannounce/internal/store"
)

// loadExport seeds a fake store from fixtures/activities_export.csv: a raw
// `activities` table dump (no header) taken after three real competitions,
// operator mistakes included.
func loadExport(t *testing.T) *fakeStore {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "fixtures", "activities_export.csv"))
	if err != nil {
		t.Fatalf("open export: %v", err)
	}
	defer f.Close()
	recs, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatalf("read export: %v", err)
	}
	ts := func(s string) *time.Time {
		if s == "" {
			return nil
		}
		v, err := time.Parse("2006-01-02 15:04:05.999999 -07:00", s)
		if err != nil {
			t.Fatalf("parse %q: %v", s, err)
		}
		return &v
	}
	strp := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	ctx := context.Background()
	s := newFakeStore()
	for _, r := range recs {
		comp := r[15]
		if _, ok := s.competitions[comp]; !ok {
			s.UpsertCompetition(ctx, store.Competition{ID: comp, Timezone: "Europe/Zurich"})
		}
		id, _ := strconv.ParseInt(r[0], 10, 64)
		room, _ := strconv.ParseInt(r[1], 10, 64)
		if _, ok := s.rooms[key{comp, room}]; !ok {
			s.InsertRoom(ctx, comp, store.Room{ID: room, Name: fmt.Sprintf("Stage %d", room)})
		}
		a := store.Activity{
			ID: id, RoomID: room, ActivityCode: r[2], Name: r[3], IsRound: r[4] == "true",
			RoundCode: strp(r[5]), RoundName: strp(r[7]),
			ScheduledStart: *ts(r[8]), ScheduledEnd: *ts(r[9]), Status: r[10],
			ActualStart: ts(r[11]), ActualEnd: ts(r[12]), TimerStartedAt: ts(r[14]),
		}
		if r[6] != "" {
			g, _ := strconv.ParseInt(r[6], 10, 32)
			gg := int32(g)
			a.GroupNumber = &gg
		}
		s.InsertActivity(ctx, comp, a)
	}
	return s
}

func suggestionsByID(t *testing.T, s store.Store, compID string) map[int64]CleanupSuggestion {
	t.Helper()
	c, err := CleanupSuggestions(context.Background(), s, compID)
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	out := map[int64]CleanupSuggestion{}
	for _, sg := range c.Suggestions {
		out[sg.ActivityID] = sg
		if testing.Verbose() {
			fmt.Printf("%-6s D%d %-8s %-16s %v–%v → %v–%v  %v\n", sg.Confidence, sg.DayNumber, sg.Room, sg.ActivityCode,
				deref(sg.ActualStartHM), deref(sg.ActualEndHM), deref(sg.SuggestedStartHM), deref(sg.SuggestedEndHM), sg.Issues)
		}
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return "·"
	}
	return *s
}

type wantSg struct {
	kind             string
	confidence       string // "" = review only, no suggested times
	startUTC, endUTC string // "" = don't check
}

func checkSuggestions(t *testing.T, got map[int64]CleanupSuggestion, want map[int64]wantSg, untouched []int64) {
	t.Helper()
	for id, w := range want {
		sg, ok := got[id]
		if !ok {
			t.Errorf("%d: no suggestion, want %s", id, w.kind)
			continue
		}
		kinds := map[string]bool{}
		for _, is := range sg.Issues {
			kinds[is.Kind] = true
		}
		if !kinds[w.kind] {
			t.Errorf("%d %s: issues %v, want kind %s", id, sg.ActivityCode, sg.Issues, w.kind)
		}
		if sg.Confidence != w.confidence {
			t.Errorf("%d %s: confidence %q, want %q", id, sg.ActivityCode, sg.Confidence, w.confidence)
		}
		if w.confidence == "" && (sg.SuggestedStartUTC != nil || sg.SuggestedEndUTC != nil) {
			t.Errorf("%d %s: review-only item carries suggested times", id, sg.ActivityCode)
		}
		if w.startUTC != "" && (sg.SuggestedStartUTC == nil || !sameISO(*sg.SuggestedStartUTC, w.startUTC)) {
			t.Errorf("%d %s: suggested start %v, want %s", id, sg.ActivityCode, deref(sg.SuggestedStartUTC), w.startUTC)
		}
		if w.endUTC != "" && (sg.SuggestedEndUTC == nil || !sameISO(*sg.SuggestedEndUTC, w.endUTC)) {
			t.Errorf("%d %s: suggested end %v, want %s", id, sg.ActivityCode, deref(sg.SuggestedEndUTC), w.endUTC)
		}
	}
	for _, id := range untouched {
		if sg, ok := got[id]; ok {
			t.Errorf("%d %s: unexpected suggestion %v", id, sg.ActivityCode, sg.Issues)
		}
	}
}

func sameISO(a, b string) bool {
	ta, e1 := time.Parse(time.RFC3339Nano, a)
	tb, e2 := time.Parse(time.RFC3339Nano, b)
	return e1 == nil && e2 == nil && ta.Equal(tb)
}

func TestCleanupSwissNationals(t *testing.T) {
	got := suggestionsByID(t, loadExport(t), "SwissNationals2026")
	checkSuggestions(t, got, map[int64]wantSg{
		// day 1: Square-1 G4 left running over lunch -> ends with its sibling G3
		6637: {"over_break", ConfidenceHigh, "", "2026-10-16T10:23:21.514376Z"},
		8:    {"break", ConfidenceHigh, "2026-10-16T10:23:21.514376Z", "2026-10-16T11:22:33.36956Z"},
		// day 1: Megaminx G3/G4 starts were corrected by hand to 11:52, G1/G2 ends weren't
		6604: {"overlap", ConfidenceHigh, "", "2026-10-16T11:52:00Z"},
		// day 2: clicked late then twice (3x3 G3 42 min, G5 5 s)
		6538: {"late_click", ConfidenceHigh, "", ""},
		6540: {"late_click", ConfidenceHigh, "", "2026-10-17T08:32:21.848124Z"},
		6599: {"late_click", ConfidenceHigh, "", ""},
		// day 2: 5BLD advanced to an hour early on both side stages
		6641: {"early_advance", ConfidenceLow, "2026-10-17T09:10:00Z", ""},
		6642: {"early_advance", ConfidenceLow, "2026-10-17T09:10:00Z", ""},
		// day 2: OH G6 running through lunch + the Cantons Cup
		6602: {"over_break", ConfidenceHigh, "", "2026-10-17T11:15:50.137Z"},
		// day 2: Multi-Blind, started at 12:40 on one stage, 1 s on the other
		6535: {"early_advance", ConfidenceLow, "2026-10-17T14:30:00Z", ""},
		6528: {"clicked_through", ConfidenceLow, "2026-10-17T14:30:00Z", ""},
		// day 3: 2x2 R2 G2 advanced to before lunch; its round is then
		// smoothed too (below), so the fix is part of that guess
		6562: {"early_advance", ConfidenceLow, "2026-10-18T11:14:32.275068Z", ""},
		6567: {"clicked_through", ConfidenceLow, "", ""},
		// day 3: the final ran 113 min, past the awards: only a human knows
		6554: {"overlong", "", "", ""},
		// last group ran 20-30 min over while the others didn't, on both
		// stages clicked together by one operator: smoothed over the round,
		// both stages in one batch, outer span kept
		6613: {"round_overrun", ConfidenceLow, "", "2026-10-17T10:10:52.719724Z"},
		6544: {"round_overrun", ConfidenceLow, "2026-10-17T14:37:19.508353Z", ""},
		6548: {"round_overrun", ConfidenceLow, "", "2026-10-17T16:10:38.990982Z"},
		6563: {"round_overrun", ConfidenceLow, "", "2026-10-18T12:13:36.413183Z"},
	}, []int64{6625, 6626, 6587, 6636, 6555, 6574})

	// a round's groups share one batch across mirrored stages
	if got[6548].Batch == "" || got[6548].Batch != got[6549].Batch || got[6548].Batch != got[6544].Batch {
		t.Errorf("333-r2 groups on both stages should share a batch: %q %q %q", got[6548].Batch, got[6549].Batch, got[6544].Batch)
	}
	// group boundaries line up across the two stages after smoothing (to
	// within the seconds between the operator's two clicks)
	if d := parseISO(got[6544].SuggestedEndUTC).Sub(*parseISO(got[6545].SuggestedEndUTC)); d > 10*time.Second || d < -10*time.Second {
		t.Errorf("mirrored stages should get matching boundaries, %v apart", d)
	}

	// lunch on day 2 shares the gap with the Cantons Cup that follows it
	lunch, cup := got[6], got[36]
	if lunch.SuggestedEndUTC == nil || cup.SuggestedStartUTC == nil || *lunch.SuggestedEndUTC != *cup.SuggestedStartUTC {
		t.Fatalf("lunch and Cantons Cup should split one gap: %+v / %+v", lunch, cup)
	}
}

func TestCleanupFMC(t *testing.T) {
	got := suggestionsByID(t, loadExport(t), "FMCEurope2026")
	checkSuggestions(t, got, map[int64]wantSg{
		1: {"overlong", "", "", ""},
		2: {"timer", ConfidenceHigh, "2026-10-10T10:45:03.817724Z", ""},
		3: {"impossible", "", "", ""}, // 28 min for a 60-min attempt
	}, nil)
}

func TestCleanupCupMBII(t *testing.T) {
	got := suggestionsByID(t, loadExport(t), "SwisscubingCupMBII2026")
	checkSuggestions(t, got, map[int64]wantSg{
		5:  {"break", ConfidenceHigh, "2026-09-19T10:36:01.501862Z", "2026-09-19T11:55:21.11741Z"},
		6:  {"break", ConfidenceHigh, "", ""},
		35: {"overlap", ConfidenceHigh, "", "2026-09-20T15:20:00Z"},
	}, []int64{3, 30, 31, 42, 10, 12, 43, 13, 32, 33, 36, 37, 40, 11, 34, 44, 38, 39, 41, 45})
}

// Applying every suggestion through AdjustTimes leaves nothing to fix, and
// the breaks end up done without ever becoming a room's Revert target.
func TestCleanupApplyConverges(t *testing.T) {
	ctx := context.Background()
	s := loadExport(t)
	for _, comp := range []string{"SwissNationals2026", "FMCEurope2026", "SwisscubingCupMBII2026"} {
		c, _ := CleanupSuggestions(ctx, s, comp)
		for _, sg := range c.Suggestions {
			if sg.Confidence == "" {
				continue
			}
			if _, err := AdjustTimes(ctx, s, comp, sg.ActivityID, parseISO(sg.SuggestedStartUTC), parseISO(sg.SuggestedEndUTC)); err != nil {
				t.Fatalf("%s %d %s: apply: %v", comp, sg.ActivityID, sg.ActivityCode, err)
			}
		}
		again, _ := CleanupSuggestions(ctx, s, comp)
		for _, sg := range again.Suggestions {
			if sg.Confidence != "" {
				t.Errorf("%s %s: still suggests a change after applying: %v", comp, sg.ActivityCode, sg.Issues)
			}
			// an applied guess (MBLD now 16:30-18:23) mustn't come back as "overlong"
			if comp == "SwissNationals2026" && (sg.ActivityID == 6528 || sg.ActivityID == 6535) {
				t.Errorf("%s: flagged again after its own correction was applied: %v", sg.ActivityCode, sg.Issues)
			}
		}
	}
	lunch, _ := s.ActivityByID(ctx, "SwissNationals2026", 8)
	if lunch.Status != "done" || lunch.ActualStart == nil || lunch.ActualEnd == nil {
		t.Fatalf("lunch should be done with times, got %+v", lunch)
	}
	if prev, _ := s.LatestDone(ctx, "SwissNationals2026", 1); prev == nil || !prev.IsRound {
		t.Fatalf("LatestDone must stay a round, got %+v", prev)
	}
}

func TestAdjustTimesBreak(t *testing.T) {
	ctx := context.Background()
	s := loadExport(t)
	start, end := ptime(t, "2026-10-16T10:25:00Z"), ptime(t, "2026-10-16T11:20:00Z")
	if _, err := AdjustTimes(ctx, s, "SwissNationals2026", 8, start, nil); err == nil {
		t.Fatalf("a break needs both start and end")
	}
	if _, err := AdjustTimes(ctx, s, "SwissNationals2026", 8, start, end); err != nil {
		t.Fatalf("adjust break: %v", err)
	}
	rep, _ := ScheduleReport(ctx, s, "SwissNationals2026", time.Time{})
	for _, a := range rep.Activities {
		if a.ActivityID == 8 && (!a.Ran || a.ActualDurationMin == nil || *a.ActualDurationMin != 55) {
			t.Fatalf("lunch should report 55 min, got %+v", a)
		}
	}
	if rep.Overall.Activities != 0 && rep.Overall.Ran > rep.Overall.Activities {
		t.Fatalf("breaks must stay out of the round stats: %+v", rep.Overall)
	}
}

// Lunch is stored on Stage 1 only; once the rounds around it are cleaned up,
// the report shows it on every stage that broke for it, timed by that
// stage's own rounds, and not on side rooms idle until mid-afternoon.
func TestReportVenueWideBreaks(t *testing.T) {
	ctx := context.Background()
	s := loadExport(t)
	const comp = "SwissNationals2026"
	c, _ := CleanupSuggestions(ctx, s, comp)
	for _, sg := range c.Suggestions {
		if sg.Confidence != "" {
			AdjustTimes(ctx, s, comp, sg.ActivityID, parseISO(sg.SuggestedStartUTC), parseISO(sg.SuggestedEndUTC))
		}
	}
	rep, err := ScheduleReport(ctx, s, comp, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	copies := map[string]ReportActivity{} // "room/code/day"
	for _, a := range rep.Activities {
		if a.Derived {
			copies[fmt.Sprintf("%s/%s/%d", a.Room, a.ActivityCode, a.DayNumber)] = a
		}
	}
	day1 := copies["Stage 2/other-lunch/1"]
	if !day1.Derived || day1.ActualStartUTC == nil || !sameISO(*day1.ActualStartUTC, "2026-10-16T10:23:21.514376Z") ||
		!sameISO(*day1.ActualEndUTC, "2026-10-16T11:22:35.014847Z") {
		t.Fatalf("day 1 lunch on Stage 2 should span its own gap, got %+v", day1)
	}
	if _, ok := copies["Stage 2/other-misc/2"]; !ok {
		t.Errorf("the Cantons Cup after lunch should show on Stage 2 too")
	}
	for k := range copies {
		if k[:7] == "Stage 3" || k[:7] == "Stage 4" || k[:7] == "Stage 1" {
			t.Errorf("unexpected break copy %s", k)
		}
	}
	if rep.Overall.Activities != 105 { // rounds in the export
		t.Errorf("breaks must stay out of the round stats: %d activities", rep.Overall.Activities)
	}
	csv, _ := ReportCSV(ctx, s, comp, time.Time{})
	if want := "is_round,derived,status"; !strings.Contains(csv, want) {
		t.Errorf("CSV header should carry the derived column")
	}
}

func TestResolveCleanup(t *testing.T) {
	ctx := context.Background()
	s := loadExport(t)
	const comp = "SwissNationals2026"
	if err := ResolveCleanup(ctx, s, comp, 999999); !errors.Is(err, ErrActivityNotFound) {
		t.Fatalf("want ErrActivityNotFound, got %v", err)
	}
	if _, ok := suggestionsByID(t, s, comp)[6554]; !ok {
		t.Fatalf("the final should be flagged before it's resolved")
	}
	if err := ResolveCleanup(ctx, s, comp, 6554); err != nil {
		t.Fatal(err)
	}
	got := suggestionsByID(t, s, comp)
	if _, ok := got[6554]; ok {
		t.Fatalf("a resolved activity must not be flagged again")
	}
	if _, ok := got[6613]; !ok {
		t.Fatalf("resolving one activity must not hide another")
	}
	rep, _ := ScheduleReport(ctx, s, comp, time.Time{})
	if n := len(rep.OperatorLog); n == 0 || rep.OperatorLog[n-1].Action != "resolve" {
		t.Fatalf("resolve should be in the operator log")
	}

	// listed apart, with why it was flagged and when it was resolved
	c, _ := CleanupSuggestions(ctx, s, comp)
	if len(c.Resolved) != 1 || c.Resolved[0].ActivityID != 6554 || c.Resolved[0].ResolvedAt == nil ||
		len(c.Resolved[0].Issues) == 0 || c.Resolved[0].Issues[0].Kind != "overlong" {
		t.Fatalf("want the final in the resolved list with its issue, got %+v", c.Resolved)
	}
	// a resolved fixable item never offers its fix
	if err := ResolveCleanup(ctx, s, comp, 6637); err != nil {
		t.Fatal(err)
	}
	c, _ = CleanupSuggestions(ctx, s, comp)
	for _, r := range c.Resolved {
		if r.Confidence != "" || r.SuggestedStartUTC != nil || r.SuggestedEndUTC != nil {
			t.Fatalf("%s: a resolved item must not carry a suggestion", r.ActivityCode)
		}
	}

	// reopening puts it back, suggestion and all
	if err := UnresolveCleanup(ctx, s, comp, 6637); err != nil {
		t.Fatal(err)
	}
	got = suggestionsByID(t, s, comp)
	if sg, ok := got[6637]; !ok || sg.Confidence != ConfidenceHigh || sg.SuggestedEndUTC == nil {
		t.Fatalf("a reopened item should be flagged again with its fix, got %+v", sg)
	}
	c, _ = CleanupSuggestions(ctx, s, comp)
	if len(c.Resolved) != 1 {
		t.Fatalf("only the final should still be resolved, got %d", len(c.Resolved))
	}
}

// Two stages split 333-r1 (Red G1/G3/G5, Blue G2/G4/G6, 20 min each from
// 10:00), each clicked by its own operator. redLast/blueLast: how long each
// stage's last group took; the others take their 20 min. Blue's clicks run
// blueOffset behind Red's, as independent clicks would.
func splitRound(t *testing.T, redLast, blueLast, blueOffset time.Duration) *fakeStore {
	t.Helper()
	ctx := context.Background()
	s := newFakeStore()
	s.UpsertCompetition(ctx, store.Competition{ID: testCompID, Timezone: "UTC"})
	base := *ptime(t, "2026-01-10T10:00:00Z")
	code := "333-r1"
	for room, name := range map[int64]string{1: "Red", 2: "Blue"} {
		s.InsertRoom(ctx, testCompID, store.Room{ID: room, Name: name})
		at := base
		if room == 2 {
			at = base.Add(blueOffset)
		}
		for i := 0; i < 3; i++ {
			g := int32(2*i + int(room))
			d := 20 * time.Minute
			if i == 2 {
				d = map[int64]time.Duration{1: redLast, 2: blueLast}[room]
			}
			st, en := at, at.Add(d)
			s.InsertActivity(ctx, testCompID, store.Activity{
				ID: int64(100 + g), RoomID: room, ActivityCode: fmt.Sprintf("333-r1-g%d", g), Name: fmt.Sprintf("G%d", g),
				IsRound: true, RoundCode: &code, GroupNumber: &g,
				ScheduledStart: base.Add(time.Duration(i) * 20 * time.Minute), ScheduledEnd: base.Add(time.Duration(i+1) * 20 * time.Minute),
				Status: "done", ActualStart: &st, ActualEnd: &en,
			})
			at = en
		}
	}
	return s
}

func TestCleanupRoundOverrunIndependentStages(t *testing.T) {
	// Red's last group +20 while Blue (clicked on its own) is clean: Red's
	// boundaries move onto Blue's group starts; Blue isn't touched.
	got := suggestionsByID(t, splitRound(t, 40*time.Minute, 20*time.Minute, 3*time.Minute), testCompID)
	checkSuggestions(t, got, map[int64]wantSg{
		101: {"round_overrun", ConfidenceLow, "2026-01-10T10:00:00Z", "2026-01-10T10:23:00Z"},
		103: {"round_overrun", ConfidenceLow, "2026-01-10T10:23:00Z", "2026-01-10T10:43:00Z"},
		105: {"round_overrun", ConfidenceLow, "2026-01-10T10:43:00Z", "2026-01-10T11:20:00Z"},
	}, []int64{102, 104, 106})
	if !strings.Contains(got[105].Issues[0].Message, "onto Blue's group starts") {
		t.Errorf("should say it used Blue's starts: %s", got[105].Issues[0].Message)
	}

	// both stages' last groups ran long, independently: a real delay
	got = suggestionsByID(t, splitRound(t, 40*time.Minute, 40*time.Minute, 3*time.Minute), testCompID)
	checkSuggestions(t, got, nil, []int64{101, 102, 103, 104, 105, 106})

	// a note on the last group explains it: left alone
	s := splitRound(t, 40*time.Minute, 20*time.Minute, 3*time.Minute)
	SetNote(context.Background(), s, testCompID, 105, "judge shortage", "x")
	checkSuggestions(t, suggestionsByID(t, s, testCompID), nil, []int64{101, 103, 105})
}
