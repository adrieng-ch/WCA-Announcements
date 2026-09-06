package wcif

import (
	"os"
	"path/filepath"
	"testing"
)

func load(t *testing.T) *Ingested {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "fixtures", "groups_demo.json"))
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	defer f.Close()
	ing, err := Load(f)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return ing
}

func TestParseActivityCode(t *testing.T) {
	cases := []struct {
		code  string
		want  *CodeParts
		isNil bool
	}{
		{"333-r1", &CodeParts{EventID: "333", RoundNumber: 1, RoundCode: "333-r1"}, false},
		{"333-r1-g2", &CodeParts{EventID: "333", RoundNumber: 1, RoundCode: "333-r1"}, false},
		{"333mbf-r1-a1", &CodeParts{EventID: "333mbf", RoundNumber: 1, RoundCode: "333mbf-r1"}, false},
		{"other-lunch", nil, true},
		{"", nil, true},
	}
	for _, c := range cases {
		got := ParseActivityCode(c.code)
		if c.isNil {
			if got != nil {
				t.Errorf("%q: want nil, got %+v", c.code, got)
			}
			continue
		}
		if got == nil || got.RoundCode != c.want.RoundCode || got.EventID != c.want.EventID {
			t.Errorf("%q: got %+v want %+v", c.code, got, c.want)
		}
	}
	if g := ParseActivityCode("333-r1-g2"); g == nil || g.GroupNumber == nil || *g.GroupNumber != 2 {
		t.Errorf("333-r1-g2 group number not parsed: %+v", g)
	}
}

func TestLoadFlattensGroups(t *testing.T) {
	ing := load(t)
	if len(ing.Rooms) != 2 {
		t.Fatalf("want 2 rooms, got %d", len(ing.Rooms))
	}
	var groups int
	for _, r := range ing.Rooms {
		for _, a := range r.Activities {
			if a.IsGroup() {
				groups++
				if a.RoundCode == "" || a.RoundName == "" {
					t.Errorf("group %s missing round_code/round_name", a.ActivityCode)
				}
			}
		}
	}
	if groups != 8 {
		t.Fatalf("want 8 group activities, got %d", groups)
	}
}

func TestOperatorUserIDs(t *testing.T) {
	ing := load(t)
	got := map[int64]bool{}
	for _, id := range ing.OperatorWCAUserIDs {
		got[id] = true
	}
	// delegate 1001 and trainee-delegate 1002 in; organizer 1003 and
	// competitor 1004 out.
	if !got[1001] || !got[1002] {
		t.Fatalf("delegates missing: %v", ing.OperatorWCAUserIDs)
	}
	if got[1003] || got[1004] {
		t.Fatalf("organizer/competitor should not be operators: %v", ing.OperatorWCAUserIDs)
	}
	if len(ing.OperatorWCAUserIDs) != 2 {
		t.Fatalf("want exactly 2 operators, got %v", ing.OperatorWCAUserIDs)
	}
}

func TestBuildSyncGroupsByRoundCode(t *testing.T) {
	ing := load(t)
	groups, mism := BuildSyncGroups(ing)
	if len(mism) != 0 {
		t.Fatalf("unexpected mismatches: %+v", mism)
	}
	// 333-r1 and 444-r1 each span both stages -> 2 split-stage clusters.
	split := 0
	for _, g := range groups {
		if g.IsSplitStage() {
			split++
		}
	}
	if split != 2 {
		t.Fatalf("want 2 split-stage sync groups, got %d of %d", split, len(groups))
	}
}
