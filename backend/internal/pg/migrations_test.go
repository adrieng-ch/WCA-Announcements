package pg

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// Every action the engine writes to announcements. Add new ones here and to
// the constraint in 0002_schedule_edits.sql.
var loggedActions = []string{
	"advance", "finish", "revert", "adjust",
	"timer_start", "timer_clear", "timer_resume",
	"resolve", "unresolve",
}

// Migrations re-run on every boot, so announcements_action_check must be
// defined in exactly one migration: two definitions means the earlier one
// re-narrows it on the next boot, and the API fails to start as soon as a
// row uses a newer action.
func TestActionConstraint(t *testing.T) {
	names, _ := fs.Glob(migrationsFS, "migrations/*.sql")
	add := regexp.MustCompile(`(?s)ADD CONSTRAINT announcements_action_check\s+CHECK \(action IN \(([^)]*)\)\)`)
	var defs []string
	var allowed string
	for _, name := range names {
		b, _ := migrationsFS.ReadFile(name)
		for _, m := range add.FindAllStringSubmatch(string(b), -1) {
			defs = append(defs, name)
			allowed = m[1]
		}
	}
	if len(defs) != 1 {
		t.Fatalf("announcements_action_check must be defined in exactly one migration, found %v", defs)
	}
	for _, a := range loggedActions {
		if !strings.Contains(allowed, "'"+a+"'") {
			t.Errorf("action %q is logged but not allowed by the constraint in %s", a, defs[0])
		}
	}
}
