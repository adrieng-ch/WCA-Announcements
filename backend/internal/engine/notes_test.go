package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSetNote(t *testing.T) {
	ctx := context.Background()
	s := loadExport(t)
	const comp = "SwissNationals2026"
	noteOf := func(id int64) ReportActivity {
		rep, err := ScheduleReport(ctx, s, comp, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range rep.Activities {
			if a.ActivityID == id && !a.Derived {
				return a
			}
		}
		t.Fatalf("activity %d not in report", id)
		return ReportActivity{}
	}

	if err := SetNote(ctx, s, comp, 999999, "x", "2017GUNT01"); !errors.Is(err, ErrActivityNotFound) {
		t.Fatalf("want ErrActivityNotFound, got %v", err)
	}
	if err := SetNote(ctx, s, comp, 6554, strings.Repeat("é", maxNoteLen+1), ""); !errors.Is(err, ErrNoteTooLong) {
		t.Fatalf("want ErrNoteTooLong, got %v", err)
	}
	if err := SetNote(ctx, s, comp, 6554, "  live stream setup took 30 min  ", "2017GUNT01"); err != nil {
		t.Fatal(err)
	}
	if a := noteOf(6554); a.Note != "live stream setup took 30 min" || a.NoteBy != "2017GUNT01" {
		t.Fatalf("note not in report (or not trimmed): %+v", a)
	}
	// any status: a pending logistics row can carry one too
	if err := SetNote(ctx, s, comp, 8, "lunch ran long", "x"); err != nil {
		t.Fatal(err)
	}
	csv, _ := ReportCSV(ctx, s, comp, time.Time{})
	if !strings.Contains(csv, ",live stream setup took 30 min\n") || !strings.HasPrefix(csv, reportCSVCols[0]) {
		t.Fatalf("note should be the CSV's last column")
	}
	if err := SetNote(ctx, s, comp, 6554, "   ", "x"); err != nil {
		t.Fatal(err)
	}
	if a := noteOf(6554); a.Note != "" || a.NoteBy != "" {
		t.Fatalf("blank note should delete it, got %+v", a)
	}
}

// The real schedule has lunch in Red Stage only; Blue Stage's TV must still
// announce it after its last round before lunch.
func TestNextOtherVenueWideBreak(t *testing.T) {
	ctx := context.Background()
	s := snSeeded(t)
	const blue = int64(2)
	for i := 0; ; i++ {
		if i > 30 {
			t.Fatalf("never reached Blue Stage's last round before lunch")
		}
		if _, err := Advance(ctx, s, snID, blue, nil); err != nil {
			t.Fatal(err)
		}
		if cur, _ := s.CurrentActivity(ctx, snID, blue); cur.ActivityCode == "sq1-r1-g4" {
			break
		}
	}
	rv, err := RoomViewOf(ctx, s, snID, blue, 3)
	if err != nil {
		t.Fatal(err)
	}
	if rv.NextOther == nil || rv.NextOther.Name != "Lunch" {
		t.Fatalf("Blue Stage should show Lunch next, got %+v", rv.NextOther)
	}
}

// The console can note the running item and, once the stage moved on, the
// one it just finished.
func TestRoomViewNotes(t *testing.T) {
	ctx := context.Background()
	s := snSeeded(t)
	const red = int64(1)
	first, _ := Advance(ctx, s, snID, red, nil)
	if err := SetNote(ctx, s, snID, first.ActivityID, "scramblers late", "x"); err != nil {
		t.Fatal(err)
	}
	rv, _ := RoomViewOf(ctx, s, snID, red, 2)
	if rv.Current == nil || rv.Current.Note != "scramblers late" || rv.Previous != nil {
		t.Fatalf("current should carry its note, nothing finished yet: %+v / %+v", rv.Current, rv.Previous)
	}
	Advance(ctx, s, snID, red, nil)
	rv, _ = RoomViewOf(ctx, s, snID, red, 2)
	if rv.Previous == nil || rv.Previous.ActivityID != first.ActivityID || rv.Previous.Note != "scramblers late" {
		t.Fatalf("previous should be the finished one with its note, got %+v", rv.Previous)
	}
	if rv.Current.Note != "" {
		t.Fatalf("the new current has no note yet, got %q", rv.Current.Note)
	}
}

// Lunch is in Red Stage's schedule only; Green Side Room has nothing on day
// 1, so it must not announce day 1's lunch (it isn't stopping for it).
func TestVenueBreakOnlyOnActiveDay(t *testing.T) {
	ctx := context.Background()
	s := snSeeded(t)
	rv, err := RoomViewOf(ctx, s, snID, 4, 2) // Green Side Room: first round on day 2
	if err != nil {
		t.Fatal(err)
	}
	if rv.NextOther != nil && rv.NextOther.Name == "Lunch" {
		t.Fatalf("an idle side room shouldn't announce another day's lunch: %+v", rv.NextOther)
	}
	fs, _ := FullStateOf(ctx, s, snID, 2)
	if fs.CompetitionName != "Swiss Nationals 2026" {
		t.Fatalf("competition_name = %q", fs.CompetitionName)
	}
}
