// Package wcif ingests a WCA WCIF schedule export into the flat, time-ordered
// per-room activity lists the announcement engine operates on.
//
// Port of the Python wcif_schedule.py. Two shaping facts from the real
// exports:
//
//  1. childActivities (WCA "groups" under a round) may be empty (round
//     granularity) or populated (group granularity). Group support is fully
//     wired: a round with childActivities contributes its group rows, each
//     tagged with RoundCode ("333-r1"), GroupNumber and the parent's
//     RoundName. Everything downstream keys on RoundCode so both granularities
//     behave alike.
//  2. The same activityCode can appear in multiple rooms at the same time (a
//     round split across stages). activityCode is NOT a unique key; the WCIF
//     activity id is.
package wcif

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"time"
)

var roundCodeRE = regexp.MustCompile(`^([a-z0-9]+)-r(\d+)(?:-g(\d+))?(?:-a(\d+))?$`)

// CodeParts is a parsed competition activity code. nil for logistics codes
// ("other-lunch") that don't match.
type CodeParts struct {
	EventID     string
	RoundNumber int
	GroupNumber *int // nil => the code refers to the round itself
	Attempt     *int
	RoundCode   string // "333-r1"
}

// ParseActivityCode breaks "333-r1-g2" into its parts, or returns nil.
func ParseActivityCode(code string) *CodeParts {
	m := roundCodeRE.FindStringSubmatch(code)
	if m == nil {
		return nil
	}
	round, _ := strconv.Atoi(m[2])
	cp := &CodeParts{
		EventID:     m[1],
		RoundNumber: round,
		RoundCode:   m[1] + "-r" + m[2],
	}
	if m[3] != "" {
		g, _ := strconv.Atoi(m[3])
		cp.GroupNumber = &g
	}
	if m[4] != "" {
		a, _ := strconv.Atoi(m[4])
		cp.Attempt = &a
	}
	return cp
}

type ScheduledActivity struct {
	ID           int64
	ActivityCode string
	Name         string
	RoomID       int64
	RoomName     string
	StartUTC     time.Time
	EndUTC       time.Time
	IsRound      bool // round OR a group in one
	EventID      string
	RoundNumber  int
	GroupNumber  *int
	RoundCode    string // "" for logistics
	RoundName    string // this row's round name (its own name for a bare round)
}

func (a ScheduledActivity) IsGroup() bool { return a.GroupNumber != nil }

type RoomSchedule struct {
	RoomID     int64
	RoomName   string
	Activities []ScheduledActivity // sorted by StartUTC, groups flattened in
}

// Assignment is one person's role in one activity (competitor / scrambler /
// runner only -- judges and other staff are dropped at ingest).
type Assignment struct {
	ActivityID int64
	PersonName string
	Role       string // "competitor" | "scrambler" | "runner"
	Station    *int
}

type Ingested struct {
	CompetitionID string
	Name          string // human-readable, e.g. "Swiss Nationals 2026"
	Timezone      string // IANA
	Rooms         []RoomSchedule
	// WCA user ids of the competition's delegates / trainee-delegates (NOT
	// organizers), from persons[].roles. Gates the operator controls.
	OperatorWCAUserIDs []int64
	// Who is competing / scrambling / running in each activity.
	Assignments []Assignment
}

// ---- raw WCIF JSON ----

type rawActivity struct {
	ID           int64         `json:"id"`
	Name         string        `json:"name"`
	ActivityCode string        `json:"activityCode"`
	StartTime    string        `json:"startTime"`
	EndTime      string        `json:"endTime"`
	Children     []rawActivity `json:"childActivities"`
}

type rawWCIF struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Persons []struct {
		Name        string   `json:"name"`
		WcaUserID   int64    `json:"wcaUserId"`
		Roles       []string `json:"roles"`
		Assignments []struct {
			ActivityID     int64  `json:"activityId"`
			AssignmentCode string `json:"assignmentCode"`
			StationNumber  *int   `json:"stationNumber"`
		} `json:"assignments"`
	} `json:"persons"`
	Schedule struct {
		Venues []struct {
			Timezone string `json:"timezone"`
			Rooms    []struct {
				ID         int64         `json:"id"`
				Name       string        `json:"name"`
				Activities []rawActivity `json:"activities"`
			} `json:"rooms"`
		} `json:"venues"`
	} `json:"schedule"`
}

// isOperatorRole reports whether a WCIF person role is allowed to run the
// announcement system. Delegates only -- organizers are deliberately excluded.
func isOperatorRole(role string) bool {
	switch role {
	case "delegate", "trainee-delegate":
		return true
	}
	return false
}

// displayRole maps a WCIF assignmentCode to the role the displays show, or ""
// to drop it (judges, data-entry, announcers, ...).
func displayRole(code string) string {
	switch code {
	case "competitor":
		return "competitor"
	case "staff-scrambler":
		return "scrambler"
	case "staff-runner":
		return "runner"
	}
	return ""
}

func parseTime(s string) (time.Time, error) {
	return time.Parse(time.RFC3339, s)
}

func parseActivity(raw rawActivity, roomID int64, roomName, roundName string) (ScheduledActivity, error) {
	start, err := parseTime(raw.StartTime)
	if err != nil {
		return ScheduledActivity{}, fmt.Errorf("activity %d startTime: %w", raw.ID, err)
	}
	end, err := parseTime(raw.EndTime)
	if err != nil {
		return ScheduledActivity{}, fmt.Errorf("activity %d endTime: %w", raw.ID, err)
	}
	rn := roundName
	if rn == "" {
		rn = raw.Name
	}
	a := ScheduledActivity{
		ID:           raw.ID,
		ActivityCode: raw.ActivityCode,
		Name:         raw.Name,
		RoomID:       roomID,
		RoomName:     roomName,
		StartUTC:     start.UTC(),
		EndUTC:       end.UTC(),
		RoundName:    rn,
	}
	if cp := ParseActivityCode(raw.ActivityCode); cp != nil {
		a.IsRound = true
		a.EventID = cp.EventID
		a.RoundNumber = cp.RoundNumber
		a.GroupNumber = cp.GroupNumber
		a.RoundCode = cp.RoundCode
	}
	return a, nil
}

// leaves returns the activities the pointer advances through: a round with
// childActivities contributes its groups (recursively), a bare round itself.
func leaves(raw rawActivity, roomID int64, roomName, roundName string) ([]ScheduledActivity, error) {
	self, err := parseActivity(raw, roomID, roomName, roundName)
	if err != nil {
		return nil, err
	}
	if len(raw.Children) == 0 {
		return []ScheduledActivity{self}, nil
	}
	var out []ScheduledActivity
	for _, c := range raw.Children {
		got, err := leaves(c, roomID, roomName, self.RoundName)
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
	}
	return out, nil
}

// Load parses a WCIF export. Single-venue only (venues[0]).
func Load(r io.Reader) (*Ingested, error) {
	var w rawWCIF
	if err := json.NewDecoder(r).Decode(&w); err != nil {
		return nil, fmt.Errorf("decode WCIF: %w", err)
	}
	if len(w.Schedule.Venues) == 0 {
		return nil, fmt.Errorf("WCIF has no venues in its schedule (not published yet?)")
	}
	venue := w.Schedule.Venues[0]
	if _, err := time.LoadLocation(venue.Timezone); err != nil {
		return nil, fmt.Errorf("venue timezone %q: %w", venue.Timezone, err)
	}

	name := w.Name
	if name == "" {
		name = w.ID
	}
	ing := &Ingested{CompetitionID: w.ID, Name: name, Timezone: venue.Timezone}

	seenOp := map[int64]bool{}
	for _, p := range w.Persons {
		if p.WcaUserID == 0 || seenOp[p.WcaUserID] {
			continue
		}
		for _, role := range p.Roles {
			if isOperatorRole(role) {
				seenOp[p.WcaUserID] = true
				ing.OperatorWCAUserIDs = append(ing.OperatorWCAUserIDs, p.WcaUserID)
				break
			}
		}
	}

	for _, p := range w.Persons {
		for _, a := range p.Assignments {
			role := displayRole(a.AssignmentCode)
			if role == "" || p.Name == "" {
				continue
			}
			ing.Assignments = append(ing.Assignments, Assignment{
				ActivityID: a.ActivityID, PersonName: p.Name, Role: role, Station: a.StationNumber,
			})
		}
	}

	for _, room := range venue.Rooms {
		rs := RoomSchedule{RoomID: room.ID, RoomName: room.Name}
		for _, ra := range room.Activities {
			got, err := leaves(ra, room.ID, room.Name, "")
			if err != nil {
				return nil, err
			}
			rs.Activities = append(rs.Activities, got...)
		}
		sort.SliceStable(rs.Activities, func(i, j int) bool {
			return rs.Activities[i].StartUTC.Before(rs.Activities[j].StartUTC)
		})
		ing.Rooms = append(ing.Rooms, rs)
	}
	if len(ing.Rooms) == 0 {
		return nil, fmt.Errorf("WCIF has no rooms in its schedule")
	}
	return ing, nil
}
