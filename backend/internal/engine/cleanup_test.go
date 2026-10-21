package engine

import (
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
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
		// day 3: 2x2 R2 G2 advanced to before lunch
		6562: {"early_advance", ConfidenceHigh, "2026-10-18T11:14:32.275068Z", ""},
		6567: {"clicked_through", ConfidenceLow, "", ""},
		// day 3: the final ran 113 min, past the awards: only a human knows
		6554: {"overlong", "", "", ""},
		6613: {"overlong", "", "", ""},
	}, []int64{6625, 6626, 6587, 6636, 6544, 6555, 6574})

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
