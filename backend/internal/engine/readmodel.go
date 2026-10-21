package engine

import (
	"context"
	"encoding/json"
	"time"

	"wcaannounce/internal/store"
	"wcaannounce/internal/wcif"
)

// ---- DTOs (snake_case JSON, mirrors the old Python API) ----

type ActivityDTO struct {
	ActivityID     int64   `json:"activity_id"`
	ActivityCode   string  `json:"activity_code"`
	Name           string  `json:"name"`
	IsRound        bool    `json:"is_round"`
	ScheduledStart string  `json:"scheduled_start"`
	ScheduledEnd   string  `json:"scheduled_end"`
	Status         string  `json:"status"`
	ActualStart    *string `json:"actual_start"`
	ActualEnd      *string `json:"actual_end"`
	TimerStartedAt *string `json:"timer_started_at"`
	TimerResumable bool    `json:"timer_resumable"` // cleared, but can be resumed as if never cleared
	RoundCode      *string `json:"round_code"`
	GroupNumber    *int32  `json:"group_number"`
	RoundName      string  `json:"round_name"`
	GroupIndex     *int    `json:"group_index,omitempty"`
	GroupCount     *int    `json:"group_count,omitempty"`
	GroupLabel     string  `json:"group_label,omitempty"`
	// Note: the organizer's explanation for this line (SetNote), "" if none.
	// Filled on a RoomView's current/previous only; console-only, the TV
	// doesn't show it.
	Note string `json:"note"`
}

type SiblingDTO struct {
	Room      string  `json:"room"`
	RoundCode *string `json:"round_code"`
	Synced    bool    `json:"synced"`
}

type SiblingStatus struct {
	Basis     *string      `json:"basis"` // "current" | "next_pending" | null
	RoundCode *string      `json:"round_code"`
	Solo      bool         `json:"solo"`
	InSync    bool         `json:"in_sync"`
	Siblings  []SiblingDTO `json:"siblings"`
	WaitingOn []string     `json:"waiting_on"`
	// siblings that already started this round while this room hasn't
	StartedWithoutUs []string `json:"started_without_us"`
	// running late: a sibling already started this room's NEXT round
	NextStarted *NextStarted `json:"next_started"`
}

type NextStarted struct {
	RoundCode string   `json:"round_code"`
	RoundName string   `json:"round_name"`
	Rooms     []string `json:"rooms"`
}

type RoomView struct {
	RoomID   int64        `json:"room_id"`
	RoomName string       `json:"room_name"`
	Current  *ActivityDTO `json:"current"`
	// Previous: the last round this stage finished, so a delay can still be
	// noted on it after the stage moved on. nil before the first finish.
	Previous      *ActivityDTO   `json:"previous"`
	NextUp        []ActivityDTO  `json:"next_up"`
	Counts        Counts         `json:"counts"`
	CanRevert     bool           `json:"can_revert"`
	SiblingStatus *SiblingStatus `json:"sibling_status"`
	// competitor/scrambler/runner lists for the current activity; nil if none
	Assignments *Assignments `json:"assignments"`
	// DayEnded: the last thing anyone did on THIS room was end a day with no
	// start since -- see day.go. Independent of every other room.
	DayEnded bool `json:"day_ended"`
	// EndedDayNumber: the 1-based competition day that just ended, valid
	// only when DayEnded is true.
	EndedDayNumber int `json:"ended_day_number,omitempty"`
	// NextDayNumber: the 1-based competition day NextUp's first entry falls
	// on, if there is one -- lets a display show "Start of Day N" once the
	// wall clock reaches that date, independent of DayEnded (which is only
	// set once someone actually finishes the prior round).
	NextDayNumber int `json:"next_day_number,omitempty"`
	// NextOther: the next logistics block (lunch, checkin, ...) before the
	// next round, if any -- informational only, never a pointer candidate.
	NextOther *OtherActivityDTO `json:"next_other"`
	// ConcurrentOthers: logistics blocks running in PARALLEL with Current
	// (e.g. cube submission for a later round's event) -- never a "next" gap,
	// see concurrentOthersOf.
	ConcurrentOthers []OtherActivityDTO `json:"concurrent_others"`
	// ParallelStarted: other stages already started the group this room is
	// about to start (next_up[0]): the console warns before the click that
	// would make a split round's starts non-simultaneous. Console only.
	ParallelStarted *ParallelStartedDTO `json:"parallel_started"`
	// DayEndedAt: when the last day_end mark for this room was logged, valid
	// only when DayEnded is true. Adjustable, see PATCH /api/rooms/{id}/day-mark.
	DayEndedAt *string `json:"day_ended_at,omitempty"`
}

// OtherActivityDTO is a non-round schedule block, shifted by the room's
// current drift so e.g. "Lunch" reads as delayed the same amount the actual
// rounds are running behind (or ahead of) plan.
type OtherActivityDTO struct {
	ActivityID     int64   `json:"activity_id"`
	Name           string  `json:"name"`
	ScheduledStart string  `json:"scheduled_start"`
	ScheduledEnd   string  `json:"scheduled_end"`
	ExpectedStart  string  `json:"expected_start"`
	ExpectedEnd    string  `json:"expected_end"`
	DriftMin       float64 `json:"drift_min"`
}

type Assignee struct {
	Name    string `json:"name"`
	Station *int32 `json:"station"`
}

type Assignments struct {
	Competitors []Assignee `json:"competitors"`
	Scramblers  []Assignee `json:"scramblers"`
	Runners     []Assignee `json:"runners"`
}

type Counts struct {
	Done    int `json:"done"`
	Pending int `json:"pending"`
}

type FullState struct {
	CompetitionID string `json:"competition_id"`
	// CompetitionName: the WCIF's human-readable name ("Swiss Nationals
	// 2026") for headers; falls back to the id.
	CompetitionName string          `json:"competition_name"`
	Timezone        string          `json:"timezone"`
	ScheduleErrors  []wcif.Mismatch `json:"schedule_errors"`
	GeneratedAt     string          `json:"generated_at"`
	Rooms           []RoomView      `json:"rooms"`
}

func nameOr(name, id string) string {
	if name != "" {
		return name
	}
	return id
}

func iso(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func isop(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := iso(*t)
	return &s
}

func roundNameOf(a store.Activity) string {
	if a.RoundName != nil && *a.RoundName != "" {
		return *a.RoundName
	}
	return a.Name
}

func toActivityDTO(a *store.Activity) *ActivityDTO {
	if a == nil {
		return nil
	}
	timer := a.TimerStartedAt
	if a.TimerHidden {
		timer = nil
	}
	return &ActivityDTO{
		ActivityID: a.ID, ActivityCode: a.ActivityCode, Name: a.Name, IsRound: a.IsRound,
		ScheduledStart: iso(a.ScheduledStart), ScheduledEnd: iso(a.ScheduledEnd),
		Status: a.Status, ActualStart: isop(a.ActualStart), ActualEnd: isop(a.ActualEnd),
		TimerStartedAt: isop(timer), TimerResumable: a.TimerHidden && a.TimerStartedAt != nil,
		RoundCode: a.RoundCode, GroupNumber: a.GroupNumber, RoundName: roundNameOf(*a),
	}
}

// withGroupInfo annotates a group DTO with "which group of how many" within
// its round in this room.
func withGroupInfo(ctx context.Context, s store.Store, compID string, roomID int64, dto *ActivityDTO) (*ActivityDTO, error) {
	if dto == nil || dto.GroupNumber == nil || dto.RoundCode == nil {
		return dto, nil
	}
	ids, err := s.GroupActivityIDs(ctx, compID, roomID, *dto.RoundCode)
	if err != nil {
		return nil, err
	}
	for i, id := range ids {
		if id == dto.ActivityID {
			idx := i + 1
			cnt := len(ids)
			dto.GroupIndex = &idx
			dto.GroupCount = &cnt
			dto.GroupLabel = "Group " + itoa(int(*dto.GroupNumber)) + " of " + itoa(cnt)
		}
	}
	return dto, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func RoomViewOf(ctx context.Context, s store.Store, compID string, roomID int64, lookahead int) (*RoomView, error) {
	room, err := s.GetRoom(ctx, compID, roomID)
	if err != nil || room == nil {
		return nil, err
	}
	cur, err := s.CurrentActivity(ctx, compID, roomID)
	if err != nil {
		return nil, err
	}
	curDTO, err := withGroupInfo(ctx, s, compID, roomID, toActivityDTO(cur))
	if err != nil {
		return nil, err
	}
	nextRows, err := s.NextUp(ctx, compID, roomID, lookahead)
	if err != nil {
		return nil, err
	}
	nextUp := make([]ActivityDTO, 0, len(nextRows))
	for i := range nextRows {
		d, err := withGroupInfo(ctx, s, compID, roomID, toActivityDTO(&nextRows[i]))
		if err != nil {
			return nil, err
		}
		nextUp = append(nextUp, *d)
	}
	done, pending, err := s.Counts(ctx, compID, roomID)
	if err != nil {
		return nil, err
	}
	comp, err := s.GetCompetition(ctx, compID)
	if err != nil {
		return nil, err
	}
	tz := ""
	if comp != nil {
		tz = comp.Timezone
	}
	loc := loadLoc(tz)
	prev, err := s.LatestDone(ctx, compID, roomID)
	if err != nil {
		return nil, err
	}
	prevDTO, err := withGroupInfo(ctx, s, compID, roomID, toActivityDTO(prev))
	if err != nil {
		return nil, err
	}
	notes, err := s.ActivityNotes(ctx, compID)
	if err != nil {
		return nil, err
	}
	for _, d := range []*ActivityDTO{curDTO, prevDTO} {
		if d != nil {
			d.Note = notes[d.ActivityID].Note
		}
	}
	// latestDone only once nothing is current: nextOtherOf's drift baseline,
	// and (below) the day number of a room that's marked ended.
	var latestDone *store.Activity
	canRevert := cur != nil
	if cur == nil {
		latestDone = prev
		// a Finish is revertible too (see Revert)
		last, err := s.LastAnnouncement(ctx, compID, roomID)
		if err != nil {
			return nil, err
		}
		canRevert = last != nil && last.Action == "finish"
	}
	nextOther, err := nextOtherOf(ctx, s, compID, roomID, cur, latestDone, nextRows, loc)
	if err != nil {
		return nil, err
	}
	concurrentOthers, err := concurrentOthersOf(ctx, s, compID, roomID, cur, loc)
	if err != nil {
		return nil, err
	}
	ss, err := siblingStatus(ctx, s, compID, roomID)
	if err != nil {
		return nil, err
	}
	var asg *Assignments
	if cur != nil {
		asg, err = assignmentsOf(ctx, s, compID, cur.ID)
		if err != nil {
			return nil, err
		}
	}
	marks, err := s.DayMarksForRoom(ctx, compID, roomID)
	if err != nil {
		return nil, err
	}
	isDayEnded := dayEnded(marks)
	var dayEndedAt *string
	if isDayEnded {
		dayEndedAt = isop(&marks[len(marks)-1].OccurredAt)
	}
	var endedDay, nextDay int
	var parallel *ParallelStartedDTO
	if (isDayEnded && latestDone != nil) || len(nextRows) > 0 {
		rows, err := s.AllActivities(ctx, compID)
		if err != nil {
			return nil, err
		}
		dayOf := dayIndexer(rows, loc)
		if len(nextRows) > 0 {
			parallel = parallelStartedOf(&nextRows[0], rows)
		}
		if isDayEnded && latestDone != nil {
			endedDay = dayOf(latestDone.ScheduledStart)
		}
		if len(nextRows) > 0 {
			nextDay = dayOf(nextRows[0].ScheduledStart)
		}
	}
	return &RoomView{
		RoomID: room.ID, RoomName: room.Name, Current: curDTO, Previous: prevDTO, NextUp: nextUp,
		Counts: Counts{Done: done, Pending: pending}, CanRevert: canRevert, SiblingStatus: ss,
		Assignments: asg, DayEnded: isDayEnded, EndedDayNumber: endedDay, NextDayNumber: nextDay,
		NextOther: nextOther, ConcurrentOthers: concurrentOthers, DayEndedAt: dayEndedAt,
		ParallelStarted: parallel,
	}, nil
}

// nextOtherOf finds the next non-round logistics block (if any) strictly
// between the current round ENDING and the next round starting, and shifts
// its displayed times by the room's current drift: how late/early the room
// is actually running, taken from whichever round is the freshest signal
// (the running one's start delta, or else the last finished one's end
// delta). The drift resets to 0 once the block falls on a different
// calendar day than the anchor -- a new day starts fresh, it doesn't
// inherit yesterday's delay. Nothing yet -> 0 drift, the originally
// scheduled times.
//
// Anchoring on the current round's END (not its start) matters: a real WCIF
// room schedule interleaves multiple event tracks running in parallel, so a
// logistics block can be scheduled to START while an unrelated round is
// still running (e.g. "Cube submission for 3x3x3 Multi-Blind" overlapping
// "5x5x5 Round 1 Group 2") -- that's prep for a LATER round, not a break
// after the current one, and anchoring on the start would wrongly surface
// it as "next" the moment the overlapping round became current.
func nextOtherOf(ctx context.Context, s store.Store, compID string, roomID int64, cur, latestDone *store.Activity, nextRounds []store.Activity, loc *time.Location) (*OtherActivityDTO, error) {
	anchor := time.Time{}
	var drift time.Duration
	switch {
	case cur != nil:
		anchor = cur.ScheduledEnd
		if cur.ActualStart != nil {
			drift = cur.ActualStart.Sub(cur.ScheduledStart)
		}
	case latestDone != nil:
		anchor = latestDone.ScheduledEnd
		if latestDone.ActualEnd != nil {
			drift = latestDone.ActualEnd.Sub(latestDone.ScheduledEnd)
		}
	}
	other, err := s.NextOtherActivity(ctx, compID, roomID, anchor)
	if err != nil {
		return nil, err
	}
	// Lunch is scheduled in one room but every stage stops for it: a stage
	// without its own logistics block coming first announces it too -- but
	// only one that has rounds that day after it (a side room idle until
	// tomorrow didn't stop for today's lunch).
	brk, err := s.NextBreak(ctx, compID, anchor)
	if err != nil {
		return nil, err
	}
	if brk != nil && len(nextRounds) > 0 && sameLocalDate(brk.ScheduledStart, nextRounds[0].ScheduledStart, loc) &&
		(other == nil || brk.ScheduledStart.Before(other.ScheduledStart)) {
		other = brk
	}
	if other == nil {
		return nil, nil
	}
	if len(nextRounds) > 0 && !other.ScheduledStart.Before(nextRounds[0].ScheduledStart) {
		return nil, nil // a real round comes first -- not "next" in any useful sense
	}
	dto := otherDTO(*other, anchor, drift, loc)
	return &dto, nil
}

// otherDTO shifts a logistics block's displayed times by `drift`, resetting
// to 0 if the block falls on a different calendar day than `anchor` -- a new
// day starts fresh, it doesn't inherit the previous day's delay.
func otherDTO(other store.Activity, anchor time.Time, drift time.Duration, loc *time.Location) OtherActivityDTO {
	if !anchor.IsZero() && !sameLocalDate(anchor, other.ScheduledStart, loc) {
		drift = 0
	}
	drift = drift.Round(time.Minute)
	return OtherActivityDTO{
		ActivityID: other.ID, Name: other.Name,
		ScheduledStart: iso(other.ScheduledStart), ScheduledEnd: iso(other.ScheduledEnd),
		ExpectedStart: iso(other.ScheduledStart.Add(drift)), ExpectedEnd: iso(other.ScheduledEnd.Add(drift)),
		DriftMin: drift.Minutes(),
	}
}

// concurrentOthersOf finds logistics blocks running in PARALLEL with the
// current round (e.g. "Cube submission for 3x3x3 Multi-Blind" overlapping
// "5x5x5 Round 1 Group 2") -- these aren't a "next" gap (see nextOtherOf)
// since they don't block the room's own round sequence, but they're still
// relevant right now and should be visible somewhere.
func concurrentOthersOf(ctx context.Context, s store.Store, compID string, roomID int64, cur *store.Activity, loc *time.Location) ([]OtherActivityDTO, error) {
	if cur == nil {
		return []OtherActivityDTO{}, nil // never null in the JSON -- the frontend doesn't guard against it
	}
	overlapping, err := s.OverlappingOtherActivities(ctx, compID, roomID, cur.ScheduledStart, cur.ScheduledEnd)
	if err != nil {
		return nil, err
	}
	var drift time.Duration
	if cur.ActualStart != nil {
		drift = cur.ActualStart.Sub(cur.ScheduledStart)
	}
	out := make([]OtherActivityDTO, 0, len(overlapping))
	for _, o := range overlapping {
		out = append(out, otherDTO(o, cur.ScheduledStart, drift, loc))
	}
	return out, nil
}

func assignmentsOf(ctx context.Context, s store.Store, compID string, activityID int64) (*Assignments, error) {
	rows, err := s.AssignmentsForActivity(ctx, compID, activityID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	a := &Assignments{Competitors: []Assignee{}, Scramblers: []Assignee{}, Runners: []Assignee{}}
	for _, r := range rows {
		e := Assignee{Name: r.PersonName, Station: r.Station}
		switch r.Role {
		case "competitor":
			a.Competitors = append(a.Competitors, e)
		case "scrambler":
			a.Scramblers = append(a.Scramblers, e)
		case "runner":
			a.Runners = append(a.Runners, e)
		}
	}
	return a, nil
}

func FullStateOf(ctx context.Context, s store.Store, compID string, lookahead int) (*FullState, error) {
	comp, err := s.GetCompetition(ctx, compID)
	if err != nil {
		return nil, err
	}
	if comp == nil {
		return &FullState{CompetitionID: compID, CompetitionName: compID, Rooms: []RoomView{}, ScheduleErrors: []wcif.Mismatch{}, GeneratedAt: iso(now())}, nil
	}
	var mism []wcif.Mismatch
	if raw := comp.ScheduleErrorsRaw; raw != "" {
		_ = json.Unmarshal([]byte(raw), &mism)
	}
	if mism == nil {
		mism = []wcif.Mismatch{}
	}
	rooms, err := s.ListRooms(ctx, compID)
	if err != nil {
		return nil, err
	}
	views := make([]RoomView, 0, len(rooms))
	for _, r := range rooms {
		v, err := RoomViewOf(ctx, s, compID, r.ID, lookahead)
		if err != nil {
			return nil, err
		}
		if v != nil {
			views = append(views, *v)
		}
	}
	return &FullState{
		CompetitionID: comp.ID, CompetitionName: nameOr(comp.Name, comp.ID), Timezone: comp.Timezone,
		ScheduleErrors: mism, GeneratedAt: iso(now()), Rooms: views,
	}, nil
}
