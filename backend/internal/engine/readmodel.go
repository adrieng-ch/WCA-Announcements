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
	RoundCode      *string `json:"round_code"`
	GroupNumber    *int32  `json:"group_number"`
	RoundName      string  `json:"round_name"`
	GroupIndex     *int    `json:"group_index,omitempty"`
	GroupCount     *int    `json:"group_count,omitempty"`
	GroupLabel     string  `json:"group_label,omitempty"`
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
}

type RoomView struct {
	RoomID        int64          `json:"room_id"`
	RoomName      string         `json:"room_name"`
	Current       *ActivityDTO   `json:"current"`
	NextUp        []ActivityDTO  `json:"next_up"`
	Counts        Counts         `json:"counts"`
	CanRevert     bool           `json:"can_revert"`
	SiblingStatus *SiblingStatus `json:"sibling_status"`
	// competitor/scrambler/runner lists for the current activity; nil if none
	Assignments *Assignments `json:"assignments"`
	// DayEnded: the last thing anyone did on THIS room was end a day with no
	// start since -- see day.go. Independent of every other room.
	DayEnded bool `json:"day_ended"`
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
	CompetitionID  string          `json:"competition_id"`
	Timezone       string          `json:"timezone"`
	ScheduleErrors []wcif.Mismatch `json:"schedule_errors"`
	GeneratedAt    string          `json:"generated_at"`
	Rooms          []RoomView      `json:"rooms"`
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
	return &ActivityDTO{
		ActivityID: a.ID, ActivityCode: a.ActivityCode, Name: a.Name, IsRound: a.IsRound,
		ScheduledStart: iso(a.ScheduledStart), ScheduledEnd: iso(a.ScheduledEnd),
		Status: a.Status, ActualStart: isop(a.ActualStart), ActualEnd: isop(a.ActualEnd),
		TimerStartedAt: isop(a.TimerStartedAt),
		RoundCode:      a.RoundCode, GroupNumber: a.GroupNumber, RoundName: roundNameOf(*a),
	}
}

// withGroupInfo annotates a group DTO with "which group of how many" within
// its round in this room.
func withGroupInfo(ctx context.Context, s store.Store, roomID int64, dto *ActivityDTO) (*ActivityDTO, error) {
	if dto == nil || dto.GroupNumber == nil || dto.RoundCode == nil {
		return dto, nil
	}
	ids, err := s.GroupActivityIDs(ctx, roomID, *dto.RoundCode)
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

func RoomViewOf(ctx context.Context, s store.Store, roomID int64, lookahead int) (*RoomView, error) {
	room, err := s.GetRoom(ctx, roomID)
	if err != nil || room == nil {
		return nil, err
	}
	cur, err := s.CurrentActivity(ctx, roomID)
	if err != nil {
		return nil, err
	}
	curDTO, err := withGroupInfo(ctx, s, roomID, toActivityDTO(cur))
	if err != nil {
		return nil, err
	}
	nextRows, err := s.NextUp(ctx, roomID, lookahead)
	if err != nil {
		return nil, err
	}
	nextUp := make([]ActivityDTO, 0, len(nextRows))
	for i := range nextRows {
		d, err := withGroupInfo(ctx, s, roomID, toActivityDTO(&nextRows[i]))
		if err != nil {
			return nil, err
		}
		nextUp = append(nextUp, *d)
	}
	done, pending, err := s.Counts(ctx, roomID)
	if err != nil {
		return nil, err
	}
	ss, err := siblingStatus(ctx, s, roomID)
	if err != nil {
		return nil, err
	}
	var asg *Assignments
	if cur != nil {
		asg, err = assignmentsOf(ctx, s, cur.ID)
		if err != nil {
			return nil, err
		}
	}
	dayEnded, err := RoomDayEnded(ctx, s, roomID)
	if err != nil {
		return nil, err
	}
	return &RoomView{
		RoomID: room.ID, RoomName: room.Name, Current: curDTO, NextUp: nextUp,
		Counts: Counts{Done: done, Pending: pending}, CanRevert: cur != nil, SiblingStatus: ss,
		Assignments: asg, DayEnded: dayEnded,
	}, nil
}

func assignmentsOf(ctx context.Context, s store.Store, activityID int64) (*Assignments, error) {
	rows, err := s.AssignmentsForActivity(ctx, activityID)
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

func FullStateOf(ctx context.Context, s store.Store, lookahead int) (*FullState, error) {
	meta, err := s.Meta(ctx)
	if err != nil {
		return nil, err
	}
	var mism []wcif.Mismatch
	if raw := meta["schedule_errors"]; raw != "" {
		_ = json.Unmarshal([]byte(raw), &mism)
	}
	if mism == nil {
		mism = []wcif.Mismatch{}
	}
	rooms, err := s.ListRooms(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]RoomView, 0, len(rooms))
	for _, r := range rooms {
		v, err := RoomViewOf(ctx, s, r.ID, lookahead)
		if err != nil {
			return nil, err
		}
		if v != nil {
			views = append(views, *v)
		}
	}
	return &FullState{
		CompetitionID: meta["competition_id"], Timezone: meta["timezone"],
		ScheduleErrors: mism, GeneratedAt: iso(now()), Rooms: views,
	}, nil
}
