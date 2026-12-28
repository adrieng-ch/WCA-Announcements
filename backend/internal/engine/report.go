package engine

import (
	"context"
	"encoding/csv"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"wcaannounce/internal/store"
	"wcaannounce/internal/wcif"
)

// ---- report DTOs ----

type ReportActivity struct {
	ActivityID   int64   `json:"activity_id"`
	Room         string  `json:"room"`
	ActivityCode string  `json:"activity_code"`
	EventID      string  `json:"event_id,omitempty"` // "" for logistics blocks
	Name         string  `json:"name"`
	RoundCode    *string `json:"round_code"`
	GroupNumber  *int32  `json:"group_number"`
	RoundName    string  `json:"round_name"`
	IsRound      bool    `json:"is_round"`
	// Derived: a venue-wide break shown on a stage other than the one it's
	// scheduled in, timed from that stage's own rounds (see breaks.go). Not
	// stored, so not adjustable; correct the rounds around it instead.
	Derived bool `json:"derived"`
	// Note: the organizer's free-text explanation for this line (SetNote),
	// "" when none. A derived break copy shows its stored row's note.
	Note                string  `json:"note"`
	NoteBy              string  `json:"note_by,omitempty"`
	Status              string  `json:"status"`
	Ran                 bool    `json:"ran"`
	StillRunning        bool    `json:"still_running"`
	ScheduledStartUTC   string  `json:"scheduled_start_utc"`
	ScheduledEndUTC     string  `json:"scheduled_end_utc"`
	ActualStartUTC      *string `json:"actual_start_utc"`
	ActualEndUTC        *string `json:"actual_end_utc"`
	ScheduledStartLocal string  `json:"scheduled_start_local"`
	ActualStartLocal    *string `json:"actual_start_local"`
	ScheduledEndLocal   string  `json:"scheduled_end_local"`
	ActualEndLocal      *string `json:"actual_end_local"`
	// Competition day (1-based) + wall-clock, for a compact "Day 2 · 09:15".
	DayNumber          int      `json:"day_number"`
	ScheduledStartHM   string   `json:"scheduled_start_hm"`
	ActualStartDay     int      `json:"actual_start_day"`
	ActualStartHM      *string  `json:"actual_start_hm"`
	ScheduledEndHM     string   `json:"scheduled_end_hm"`
	ActualEndDay       int      `json:"actual_end_day"`
	ActualEndHM        *string  `json:"actual_end_hm"`
	StartDeltaMin      *float64 `json:"start_delta_min"`
	EndDeltaMin        *float64 `json:"end_delta_min"`
	PlannedDurationMin *float64 `json:"planned_duration_min"`
	ActualDurationMin  *float64 `json:"actual_duration_min"`
	DurationDeltaMin   *float64 `json:"duration_delta_min"`
}

type Stats struct {
	N         int     `json:"n"`
	MeanMin   float64 `json:"mean_min"`
	MedianMin float64 `json:"median_min"`
	MinMin    float64 `json:"min_min"`
	MaxMin    float64 `json:"max_min"`
}

type RoomSummary struct {
	Room                  string   `json:"room"`
	Activities            int      `json:"activities"`
	Ran                   int      `json:"ran"`
	NotRun                int      `json:"not_run"`
	FirstActualStartLocal *string  `json:"first_actual_start_local"`
	LastActualEndLocal    *string  `json:"last_actual_end_local"`
	PlannedWindowMin      *float64 `json:"planned_window_min"`
	ActualWindowMin       *float64 `json:"actual_window_min"`
	StartDelta            *Stats   `json:"start_delta"`
	DurationDelta         *Stats   `json:"duration_delta"`
}

// NonSimultaneousStart is a split round's parallel groups whose recorded
// starts are more than desyncThreshold apart -- for the delegate report.
// From the recorded times as they stand (correct a late click with adjust
// and it drops off); notes say why.
type NonSimultaneousStart struct {
	RoundName        string                 `json:"round_name"`
	RoundCode        string                 `json:"round_code"`
	DayNumber        int                    `json:"day_number"`
	ScheduledStartHM string                 `json:"scheduled_start_hm"`
	SpreadMin        float64                `json:"spread_min"`
	Stages           []NonSimultaneousStage `json:"stages"` // earliest first
}

type NonSimultaneousStage struct {
	Room          string  `json:"room"`
	ActivityID    int64   `json:"activity_id"`
	Name          string  `json:"name"`
	ActualStartHM string  `json:"actual_start_hm"`
	AfterFirstMin float64 `json:"after_first_min"` // how long after the earliest stage
	Note          string  `json:"note"`
}

type BiggestSlip struct {
	Room           string  `json:"room"`
	Name           string  `json:"name"`
	StartedLateMin float64 `json:"started_late_min"`
}

type Overall struct {
	Activities   int          `json:"activities"`
	Ran          int          `json:"ran"`
	NotRun       int          `json:"not_run"`
	StillRunning int          `json:"still_running"`
	StartDelta   *Stats       `json:"start_delta"`
	BiggestSlip  *BiggestSlip `json:"biggest_slip"`
}

type LogEntryDTO struct {
	Room            string `json:"room"`
	ActivityCode    string `json:"activity_code"`
	Name            string `json:"name"`
	Action          string `json:"action"`
	OccurredAtUTC   string `json:"occurred_at_utc"`
	OccurredAtLocal string `json:"occurred_at_local"`
	OccurredAtDay   int    `json:"occurred_at_day"`
	OccurredAtHM    string `json:"occurred_at_hm"`
}

type Report struct {
	CompetitionID   string           `json:"competition_id"`
	CompetitionName string           `json:"competition_name"`
	Timezone        string           `json:"timezone"`
	GeneratedAt     string           `json:"generated_at"`
	Complete        bool             `json:"complete"`
	Rooms           []RoomSummary    `json:"rooms"`
	Overall         Overall          `json:"overall"`
	Activities      []ReportActivity `json:"activities"`
	OperatorLog     []LogEntryDTO    `json:"operator_log"`
	// NonSimultaneousStarts: [] when every split round started together.
	NonSimultaneousStarts []NonSimultaneousStart `json:"non_simultaneous_starts"`
}

// ---- helpers ----

func round1(f float64) float64 { return math.Round(f*10) / 10 }

func deltaMin(a, b *time.Time) *float64 {
	if a == nil || b == nil {
		return nil
	}
	v := round1(a.Sub(*b).Minutes())
	return &v
}

func fmtLocal(t *time.Time, loc *time.Location) *string {
	if t == nil {
		return nil
	}
	s := t.In(loc).Format("Mon 2006-01-02 15:04")
	return &s
}

func hm(t *time.Time, loc *time.Location) *string {
	if t == nil {
		return nil
	}
	s := t.In(loc).Format("15:04")
	return &s
}

// dayIndexer maps a timestamp to the 1-based competition day (0 if it falls
// outside the scheduled days).
func dayIndexer(rows []store.Activity, loc *time.Location) func(time.Time) int {
	seen := map[string]bool{}
	for _, a := range rows {
		seen[a.ScheduledStart.In(loc).Format("2006-01-02")] = true
	}
	days := make([]string, 0, len(seen))
	for d := range seen {
		days = append(days, d)
	}
	sort.Strings(days)
	idx := make(map[string]int, len(days))
	for i, d := range days {
		idx[d] = i + 1
	}
	return func(t time.Time) int { return idx[t.In(loc).Format("2006-01-02")] }
}

func statsOf(vals []*float64) *Stats {
	var xs []float64
	for _, v := range vals {
		if v != nil {
			xs = append(xs, *v)
		}
	}
	if len(xs) == 0 {
		return nil
	}
	sort.Float64s(xs)
	var sum float64
	for _, x := range xs {
		sum += x
	}
	var median float64
	if n := len(xs); n%2 == 1 {
		median = xs[n/2]
	} else {
		median = (xs[n/2-1] + xs[n/2]) / 2
	}
	return &Stats{
		N: len(xs), MeanMin: round1(sum / float64(len(xs))), MedianMin: round1(median),
		MinMin: round1(xs[0]), MaxMin: round1(xs[len(xs)-1]),
	}
}

// ScheduleReport builds the end-of-competition planned-vs-actual export.
// Positive deltas mean LATE. Durations are in minutes.
func ScheduleReport(ctx context.Context, s store.Store, compID string, at time.Time) (*Report, error) {
	if at.IsZero() {
		at = now()
	}
	comp, err := s.GetCompetition(ctx, compID)
	if err != nil {
		return nil, err
	}
	tz, compName := "", compID
	if comp != nil {
		tz, compName = comp.Timezone, nameOr(comp.Name, compID)
	}
	loc := loadLoc(tz)

	rows, err := s.AllActivities(ctx, compID)
	if err != nil {
		return nil, err
	}
	dayOf := dayIndexer(rows, loc)
	notes, err := s.ActivityNotes(ctx, compID)
	if err != nil {
		return nil, err
	}

	// Every stage that broke for a venue-wide break gets its own row for it.
	type reportRow struct {
		store.Activity
		derived bool
	}
	all := make([]reportRow, 0, len(rows))
	for _, a := range rows {
		all = append(all, reportRow{Activity: a})
	}
	for _, f := range breakFills(rows, dayOf) {
		if f.RoomID == f.Activity.RoomID {
			continue // the stored row itself
		}
		c := f.Activity
		c.RoomID, c.RoomName, c.Status = f.RoomID, f.RoomName, "done"
		c.ActualStart, c.ActualEnd = new(f.Start), new(f.End)
		all = append(all, reportRow{Activity: c, derived: true})
	}
	sort.SliceStable(all, func(i, j int) bool { // AllActivities' order
		a, b := all[i], all[j]
		if a.RoomName != b.RoomName {
			return a.RoomName < b.RoomName
		}
		if !a.ScheduledStart.Equal(b.ScheduledStart) {
			return a.ScheduledStart.Before(b.ScheduledStart)
		}
		return a.ActivityCode < b.ActivityCode
	})

	acts := make([]ReportActivity, 0, len(all))
	for _, row := range all {
		a := row.Activity
		ss, se, as, ae := a.ScheduledStart, a.ScheduledEnd, a.ActualStart, a.ActualEnd
		stillRunning := a.Status == "current"
		var effEnd *time.Time
		if ae != nil {
			effEnd = ae
		} else if stillRunning {
			t := at
			effEnd = &t
		}
		plannedDur := deltaMin(&se, &ss)
		actualDur := deltaMin(effEnd, as)
		var durDelta *float64
		if plannedDur != nil && actualDur != nil {
			v := round1(*actualDur - *plannedDur)
			durDelta = &v
		}
		actualDay := 0
		if as != nil {
			actualDay = dayOf(*as)
		}
		actualEndDay := 0
		if ae != nil {
			actualEndDay = dayOf(*ae)
		}
		var eventID string
		if cp := wcif.ParseActivityCode(a.ActivityCode); cp != nil {
			eventID = cp.EventID
		}
		acts = append(acts, ReportActivity{
			ActivityID: a.ID, EventID: eventID,
			Room: a.RoomName, ActivityCode: a.ActivityCode, Name: a.Name,
			RoundCode: a.RoundCode, GroupNumber: a.GroupNumber, RoundName: roundNameOf(a),
			IsRound: a.IsRound, Derived: row.derived, Note: notes[a.ID].Note, NoteBy: notes[a.ID].UpdatedBy, Status: a.Status, Ran: as != nil, StillRunning: stillRunning,
			ScheduledStartUTC: iso(ss), ScheduledEndUTC: iso(se),
			ActualStartUTC: isop(as), ActualEndUTC: isop(ae),
			ScheduledStartLocal: *fmtLocal(&ss, loc), ScheduledEndLocal: *fmtLocal(&se, loc),
			ActualStartLocal: fmtLocal(as, loc), ActualEndLocal: fmtLocal(ae, loc),
			DayNumber: dayOf(ss), ScheduledStartHM: ss.In(loc).Format("15:04"),
			ActualStartDay: actualDay, ActualStartHM: hm(as, loc),
			ScheduledEndHM: se.In(loc).Format("15:04"),
			ActualEndDay:   actualEndDay, ActualEndHM: hm(ae, loc),
			StartDeltaMin: deltaMin(as, &ss), EndDeltaMin: deltaMin(effEnd, &se),
			PlannedDurationMin: plannedDur, ActualDurationMin: actualDur, DurationDeltaMin: durDelta,
		})
	}

	logRows, err := s.OperatorLog(ctx, compID)
	if err != nil {
		return nil, err
	}
	logs := make([]LogEntryDTO, 0, len(logRows))
	for _, e := range logRows {
		t := e.OccurredAt
		local := ""
		if l := fmtLocal(&t, loc); l != nil {
			local = *l
		}
		logs = append(logs, LogEntryDTO{
			Room: e.RoomName, ActivityCode: e.ActivityCode, Name: e.ActivityName,
			Action: e.Action, OccurredAtUTC: iso(t), OccurredAtLocal: local,
			OccurredAtDay: dayOf(t), OccurredAtHM: t.In(loc).Format("15:04"),
		})
	}

	// Per-room day_end/day_start marks interleave into the same timeline --
	// no activity of their own, so ActivityCode/Name are left blank; the
	// action string alone is "day_end" / "day_start".
	rooms, err := s.ListRooms(ctx, compID)
	if err != nil {
		return nil, err
	}
	roomName := make(map[int64]string, len(rooms))
	for _, r := range rooms {
		roomName[r.ID] = r.Name
	}
	marks, err := s.AllDayMarks(ctx, compID)
	if err != nil {
		return nil, err
	}
	for _, m := range marks {
		t := m.OccurredAt
		local := ""
		if l := fmtLocal(&t, loc); l != nil {
			local = *l
		}
		logs = append(logs, LogEntryDTO{
			Room: roomName[m.RoomID], Action: m.Action, OccurredAtUTC: iso(t), OccurredAtLocal: local,
			OccurredAtDay: dayOf(t), OccurredAtHM: t.In(loc).Format("15:04"),
		})
	}
	// Stable: an auto day_end fired by Finish shares Finish's own timestamp
	// exactly (it's a direct side effect -- see day.go), and should read as
	// happening right after it, not before, on a tie.
	sort.SliceStable(logs, func(i, j int) bool {
		// string comparison would mis-order an exact-second timestamp against
		// a fractional-second one in the same second (no "." always sorts
		// after one with "."); parse instead.
		return parseISO(&logs[i].OccurredAtUTC).Before(*parseISO(&logs[j].OccurredAtUTC))
	})

	// Non-round logistics blocks (lunch, checkin, ...) are never Advanced/
	// Finished through (see NextOtherActivity), so they'd sit "pending"
	// forever -- wrongly inflating not-run counts and permanently blocking
	// "complete". Keep them in the raw activity listing below for the
	// record, but out of every stat that assumes a done/pending lifecycle.
	trackable := make([]ReportActivity, 0, len(acts))
	for _, a := range acts {
		if a.IsRound {
			trackable = append(trackable, a)
		}
	}

	complete := len(trackable) > 0
	for _, a := range trackable {
		if a.Status != "done" {
			complete = false
			break
		}
	}

	return &Report{
		CompetitionID: compID, CompetitionName: compName, Timezone: tz,
		GeneratedAt: iso(at), Complete: complete,
		Rooms: roomSummaries(trackable, loc), Overall: overallSummary(trackable),
		Activities: acts, OperatorLog: logs,
		NonSimultaneousStarts: nonSimultaneous(rows, notes, dayOf, loc),
	}, nil
}

func nonSimultaneous(rows []store.Activity, notes map[int64]store.ActivityNote, dayOf func(time.Time) int, loc *time.Location) []NonSimultaneousStart {
	out := []NonSimultaneousStart{}
	for _, sl := range desyncSlots(rows) {
		first := *sl.Acts[0].ActualStart
		ns := NonSimultaneousStart{
			RoundName: roundNameOf(sl.Acts[0]), RoundCode: sl.RoundCode,
			DayNumber: dayOf(sl.ScheduledStart), ScheduledStartHM: sl.ScheduledStart.In(loc).Format("15:04"),
			SpreadMin: round1(sl.Spread.Minutes()),
		}
		for _, a := range sl.Acts {
			ns.Stages = append(ns.Stages, NonSimultaneousStage{
				Room: a.RoomName, ActivityID: a.ID, Name: a.Name,
				ActualStartHM: a.ActualStart.In(loc).Format("15:04"),
				AfterFirstMin: round1(a.ActualStart.Sub(first).Minutes()),
				Note:          notes[a.ID].Note,
			})
		}
		out = append(out, ns)
	}
	return out
}

func parseISO(s *string) *time.Time {
	if s == nil {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, *s)
	if err != nil {
		return nil
	}
	return &t
}

func roomSummaries(acts []ReportActivity, loc *time.Location) []RoomSummary {
	names := map[string]bool{}
	var order []string
	for _, a := range acts {
		if !names[a.Room] {
			names[a.Room] = true
			order = append(order, a.Room)
		}
	}
	sort.Strings(order)

	out := []RoomSummary{} // non-nil so JSON is [] not null when there are no activities
	for _, room := range order {
		var rows, ran []ReportActivity
		for _, a := range acts {
			if a.Room != room {
				continue
			}
			rows = append(rows, a)
			if a.Ran {
				ran = append(ran, a)
			}
		}
		var starts, ends, schedStarts, schedEnds []*time.Time
		for _, a := range rows {
			s := parseISO(&a.ScheduledStartUTC)
			e := parseISO(&a.ScheduledEndUTC)
			schedStarts = append(schedStarts, s)
			schedEnds = append(schedEnds, e)
		}
		for _, a := range ran {
			starts = append(starts, parseISO(a.ActualStartUTC))
			if a.ActualEndUTC != nil {
				ends = append(ends, parseISO(a.ActualEndUTC))
			}
		}
		sd := statsOf(collect(ran, func(a ReportActivity) *float64 { return a.StartDeltaMin }))
		dd := statsOf(collect(ran, func(a ReportActivity) *float64 { return a.DurationDeltaMin }))
		sum := RoomSummary{
			Room: room, Activities: len(rows), Ran: len(ran), NotRun: len(rows) - len(ran),
			StartDelta: sd, DurationDelta: dd,
		}
		if mn := minTime(starts); mn != nil {
			sum.FirstActualStartLocal = fmtLocal(mn, loc)
		}
		if mx := maxTime(ends); mx != nil {
			sum.LastActualEndLocal = fmtLocal(mx, loc)
		}
		if a, b := minTime(schedStarts), maxTime(schedEnds); a != nil && b != nil {
			sum.PlannedWindowMin = deltaMin(b, a)
		}
		if a, b := minTime(starts), maxTime(ends); a != nil && b != nil {
			sum.ActualWindowMin = deltaMin(b, a)
		}
		out = append(out, sum)
	}
	return out
}

func overallSummary(acts []ReportActivity) Overall {
	var ran []ReportActivity
	notRun, still := 0, 0
	for _, a := range acts {
		if a.Ran {
			ran = append(ran, a)
		}
		if a.Status == "pending" {
			notRun++
		}
		if a.StillRunning {
			still++
		}
	}
	o := Overall{
		Activities: len(acts), Ran: len(ran), NotRun: notRun, StillRunning: still,
		StartDelta:  statsOf(collect(ran, func(a ReportActivity) *float64 { return a.StartDeltaMin })),
		BiggestSlip: biggestSlipOf(ran),
	}
	return o
}

// biggestSlipOf finds the activity among `ran` that started latest relative
// to its own schedule (nil if none ran, or none carry a start delta).
func biggestSlipOf(ran []ReportActivity) *BiggestSlip {
	var worst *ReportActivity
	for i := range ran {
		if ran[i].StartDeltaMin == nil {
			continue
		}
		if worst == nil || (*ran[i].StartDeltaMin) > *worst.StartDeltaMin {
			worst = &ran[i]
		}
	}
	if worst == nil || worst.StartDeltaMin == nil {
		return nil
	}
	return &BiggestSlip{Room: worst.Room, Name: worst.Name, StartedLateMin: *worst.StartDeltaMin}
}

func collect(xs []ReportActivity, f func(ReportActivity) *float64) []*float64 {
	out := make([]*float64, 0, len(xs))
	for _, x := range xs {
		out = append(out, f(x))
	}
	return out
}

func minTime(ts []*time.Time) *time.Time {
	var m *time.Time
	for _, t := range ts {
		if t == nil {
			continue
		}
		if m == nil || t.Before(*m) {
			m = t
		}
	}
	return m
}

func maxTime(ts []*time.Time) *time.Time {
	var m *time.Time
	for _, t := range ts {
		if t == nil {
			continue
		}
		if m == nil || t.After(*m) {
			m = t
		}
	}
	return m
}

// ---- CSV ----

func f2s(v *float64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}

func s2s(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

var reportCSVCols = []string{
	"activity_id", "room", "day", "activity_code", "name", "round_code", "group_number", "is_round", "derived", "status",
	"scheduled_start_local", "actual_start_local", "start_delta_min",
	"scheduled_end_local", "actual_end_local", "end_delta_min",
	"planned_duration_min", "actual_duration_min", "duration_delta_min",
	"scheduled_start_utc", "actual_start_utc", "scheduled_end_utc", "actual_end_utc",
	"note",
}

func ReportCSV(ctx context.Context, s store.Store, compID string, at time.Time) (string, error) {
	rep, err := ScheduleReport(ctx, s, compID, at)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.Write(reportCSVCols)
	for _, a := range rep.Activities {
		grp := ""
		if a.GroupNumber != nil {
			grp = itoa(int(*a.GroupNumber))
		}
		_ = w.Write([]string{
			strconv.FormatInt(a.ActivityID, 10), a.Room, itoa(a.DayNumber), a.ActivityCode, a.Name, s2s(a.RoundCode), grp, strconv.FormatBool(a.IsRound), strconv.FormatBool(a.Derived), a.Status,
			a.ScheduledStartLocal, s2s(a.ActualStartLocal), f2s(a.StartDeltaMin),
			a.ScheduledEndLocal, s2s(a.ActualEndLocal), f2s(a.EndDeltaMin),
			f2s(a.PlannedDurationMin), f2s(a.ActualDurationMin), f2s(a.DurationDeltaMin),
			a.ScheduledStartUTC, s2s(a.ActualStartUTC), a.ScheduledEndUTC, s2s(a.ActualEndUTC),
			a.Note,
		})
	}
	w.Flush()
	return b.String(), w.Error()
}

func LogCSV(ctx context.Context, s store.Store, compID string) (string, error) {
	rep, err := ScheduleReport(ctx, s, compID, time.Time{})
	if err != nil {
		return "", err
	}
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.Write([]string{"occurred_at_local", "room", "action", "activity_code", "name", "occurred_at_utc"})
	for _, e := range rep.OperatorLog {
		_ = w.Write([]string{e.OccurredAtLocal, e.Room, e.Action, e.ActivityCode, e.Name, e.OccurredAtUTC})
	}
	w.Flush()
	return b.String(), w.Error()
}
