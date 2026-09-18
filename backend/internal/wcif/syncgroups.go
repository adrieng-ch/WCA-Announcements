package wcif

import (
	"sort"
	"time"
)

// RoundInstance is one room's slice of one round: every group of round_code
// scheduled in that room, collapsed to a single span. Round-granularity comp:
// wraps one activity. Group-granularity comp: wraps that room's groups.
// StartUTC is the first group's start -- when the regulation says every
// stage's round must begin.
type RoundInstance struct {
	RoomID      int64
	RoomName    string
	RoundCode   string
	EventID     string
	RoundNumber int
	StartUTC    time.Time
	EndUTC      time.Time
	Name        string // round name
	GroupCount  int
}

// RoundInstances collapses each room's activities into per-(room, round_code)
// instances.
func RoundInstances(ing *Ingested) []RoundInstance {
	var out []RoundInstance
	for _, room := range ing.Rooms {
		byRound := map[string][]ScheduledActivity{}
		var order []string
		for _, a := range room.Activities {
			if !a.IsRound || a.RoundCode == "" {
				continue
			}
			if _, ok := byRound[a.RoundCode]; !ok {
				order = append(order, a.RoundCode)
			}
			byRound[a.RoundCode] = append(byRound[a.RoundCode], a)
		}
		for _, rc := range order {
			acts := byRound[rc]
			sort.SliceStable(acts, func(i, j int) bool { return acts[i].StartUTC.Before(acts[j].StartUTC) })
			first := acts[0]
			end := acts[0].EndUTC
			groups := 0
			for _, a := range acts {
				if a.EndUTC.After(end) {
					end = a.EndUTC
				}
				if a.IsGroup() {
					groups++
				}
			}
			name := first.RoundName
			if name == "" {
				name = rc
			}
			out = append(out, RoundInstance{
				RoomID: room.RoomID, RoomName: room.RoomName,
				RoundCode: rc, EventID: first.EventID, RoundNumber: first.RoundNumber,
				StartUTC: first.StartUTC, EndUTC: end, Name: name, GroupCount: groups,
			})
		}
	}
	return out
}

// SyncGroup is an informational cluster of round instances that regs say
// should start together. Clustering is by round_code, so two stages running
// different groups of the same round at the same start are one cluster. It is
// a LABEL, not a control unit -- the engine advances each room independently.
type SyncGroup struct {
	RoundCode string
	StartUTC  time.Time
	EndUTC    time.Time
	Members   []RoundInstance
}

func (g SyncGroup) IsSplitStage() bool {
	seen := map[int64]bool{}
	for _, m := range g.Members {
		seen[m.RoomID] = true
	}
	return len(seen) > 1
}

// Mismatch is a round_code that starts at more than one time across rooms --
// the ingestion-time pre-competition gate. A non-empty slice must be resolved
// (fix the source schedule, or accept it) before going live; nothing
// downstream catches it.
type Mismatch struct {
	RoundCode  string   `json:"round_code"`
	LocalStart string   `json:"local_start"`
	Rooms      []string `json:"rooms"`
}

// BuildSyncGroups clusters round instances by (round_code, start) across all
// rooms and returns any start-time mismatches as data.
func BuildSyncGroups(ing *Ingested) ([]SyncGroup, []Mismatch) {
	loc, _ := time.LoadLocation(ing.Timezone)
	if loc == nil {
		loc = time.UTC
	}

	type key struct {
		code  string
		start int64
	}
	buckets := map[key][]RoundInstance{}
	var order []key
	for _, ri := range RoundInstances(ing) {
		k := key{ri.RoundCode, ri.StartUTC.Unix()}
		if _, ok := buckets[k]; !ok {
			order = append(order, k)
		}
		buckets[k] = append(buckets[k], ri)
	}

	var groups []SyncGroup
	for _, k := range order {
		members := buckets[k]
		end := members[0].EndUTC
		for _, m := range members {
			if m.EndUTC.After(end) {
				end = m.EndUTC
			}
		}
		groups = append(groups, SyncGroup{
			RoundCode: k.code, StartUTC: members[0].StartUTC, EndUTC: end, Members: members,
		})
	}
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].StartUTC.Before(groups[j].StartUTC) })

	// start-time mismatch check
	startsByCode := map[string]map[int64]bool{}
	for _, g := range groups {
		if startsByCode[g.RoundCode] == nil {
			startsByCode[g.RoundCode] = map[int64]bool{}
		}
		startsByCode[g.RoundCode][g.StartUTC.Unix()] = true
	}
	var mismatches []Mismatch
	for _, g := range groups {
		if len(startsByCode[g.RoundCode]) <= 1 {
			continue
		}
		rooms := make([]string, 0, len(g.Members))
		for _, m := range g.Members {
			rooms = append(rooms, m.RoomName)
		}
		mismatches = append(mismatches, Mismatch{
			RoundCode:  g.RoundCode,
			LocalStart: g.StartUTC.In(loc).Format("Mon 15:04"),
			Rooms:      rooms,
		})
	}
	return groups, mismatches
}
