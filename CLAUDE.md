# WCA round announcement system: design brief

Context for picking this project up in Claude Code. This summarizes decisions
that aren't obvious from the code and are easy to accidentally reverse. The
domain reasoning was worked out against real schedules (SwissNationals2026,
SwisscubingCupIV2026, ResoLucens2026).

## What this is

Pulls a WCA competition's schedule (public WCIF API), shows "what's happening
now" per room/stage on a public web app, and lets an organizer manually
advance that state: the schedule is a plan, not ground truth, since comps
run early/late constantly. The organizer's click is authoritative; nothing
auto-advances on clock time. At the end it produces a planned-vs-actual
report. **Multi-competition**: several competitions can be loaded and run
live at once, and every one ever loaded stays in the database as history
(see "Multi-competition support" below). This replaced an earlier v1 that
only ever held one globally-loaded competition; that design is gone.

## Stack & layout

- `backend/`: Go service (chi router, **sqlc** + **pgx/v5** over Postgres,
  SSE for live updates, WCA OAuth). This is the only place domain logic
  lives.
- `frontend/`: **Next.js App Router** + Tailwind. Every browser request goes
  through `frontend/app/api/**` route handlers that **proxy** to the Go API
  and relay cookies, so the session cookie lives on the web origin and the Go
  service can stay private.
- `compose.yaml`: `docker compose up -d db` for just Postgres (dev), or
  `docker compose --profile full up --build` (`make up`) for db + api + web
  all containerised (`backend/Dockerfile` distroless-static,
  `frontend/Dockerfile` Next standalone; root `.env` feeds WCA secrets in).
  `Makefile`: `make db api web` / `make test` / `make up down logs`.

The Go module path is `wcaannounce`. Run tests with `cd backend && go test
./...` (the engine + wcif packages are covered against an in-memory fake
store, no DB needed). `internal/engine/swissnats_sim_test.go` replays the real
SwissNationals2026 WCIF (`fixtures/swissnationals2026.json`) on a fake clock
(`engine.now` is a var): on-time and late weekends, undo, timers,
reconcile edits, multi-tenant, plus randomised operator sessions checked
against state invariants (`SN_SIM_SESSIONS=N` for more, `SN_SIM_SEED_START`
to shard seeds across processes, `SN_SIM_WCIF=path` to replay another
export of the same competition). `swissnats_reconcile_sim_test.go` adds
the TV assignment list tracking each stage and random delegate schedule
edits (`Reconcile`) mixed into random operator sessions. `frontend`: `bun run typecheck` / `bun run build`.

## Multi-competition support

The tenant key is the WCA competition id string (e.g. `SwissNationals2026`,
`wcif.Ingested.CompetitionID`): every table (`rooms`, `activities`,
`sync_groups`, `sync_group_rooms`, `announcements`, `assignments`,
`day_marks`) carries a `competition_id` column and its primary key is
`(competition_id, id)`, since WCIF room/activity ids are only unique
_within_ one competition's export, not globally. A `competitions` table
(migration `0006_competitions.sql`) is the anchor every other table
references, and replaced the old generic `meta` key-value table: its
columns (`timezone`, `wcif_path`, `schedule_errors`, `authorized_user_ids`)
are what `meta[...]` used to hold.

Consequently almost every `store.Store` method and every `engine` function
takes a `competitionID string` as its first real argument (after `ctx`).
This is not optional plumbing, it's what keeps two competitions loaded at
once from corrupting each other when their WCIF ids collide (which they
will: WCIF ids are small integers scoped per export). `store.Reset` is gone;
`ResetCompetition(ctx, competitionID)` deletes only that one competition's
rows (cascades via FK), never a global `TRUNCATE`.

**History is just data that stays.** There's no "archived" or "locked"
state: a finished competition's rows simply stay in `competitions` /
`rooms` / `activities` forever, still readable and still correctable
(Advance/Revert/AdjustTimes) by its delegates, exactly like a live one.
`GET /api/competitions/local` lists every competition ever loaded (id, name,
room count, `active` = has any pending/current in-schedule round activity).

The SSE hub is now a `hubSet` (`internal/httpx/sse.go`) keyed by competition
id, created lazily; each competition's subscribers are independent.

Frontend routing is path-based: `/[compId]/...` (console, `/display/
[roomId]`, `/admin`, `/report`), so TVs and consoles in different halls can
each pin a URL to their own competition. Every competition page except the TV
display shares `components/AppBar.tsx` (breadcrumb, Stages / Console /
Report tabs, sign-in state; page controls go in its `actions` row, which
wraps rather than scrolls so dropdowns aren't clipped). The console's
"This device" menu (`ConsoleSettingsMenu`, `lib/consoleSettings.ts`) keeps
per-device preferences in localStorage only: stages shown on this device
(per competition), large buttons, compact cards, sound (WebAudio tones on
own clicks + an alert when a parallel group waits 3+ min). Once every
round has run, the console shows a "wrap up" banner and the report swaps
its progress bar for `WrapUp`, a checklist: apply fixes, review the rest,
note non-simultaneous starts (editable in place), print. `/` is the competition picker/home
(`components/SetupPanel.tsx`): lists local competitions and searches WCA to
load a new one. There is no more top-level `/setup`, `/admin`, `/display`,
or `/report` route.

## Data source

```
GET https://www.worldcubeassociation.org/api/v0/competitions/{compId}/wcif/public
```

No auth. Schedule shape: `schedule.venues[].rooms[].activities[]`, each with
`startTime`/`endTime` (UTC) and an `activityCode` (`333-r1`, `333-r1-g2`,
`333mbf-r1-a1`, `other-lunch`). Timestamps are UTC; the venue carries an IANA
`timezone`: always convert for display, never show raw `Z` times.

**`activityCode` is not a unique key.** The same code can appear in multiple
rooms at the same time (a round split across stages). The WCIF `id` is the
real key within one competition; the schema uses WCIF ids directly for
`rooms.id` / `activities.id`, scoped by `competition_id` (see
"Multi-competition support") since those ids are not unique _across_
competitions.

### Groups

`childActivities` (WCA "groups" under a round) may be empty (round
granularity) or populated (group granularity). **Both are fully supported and
run through identical code paths.** When a round carries `childActivities`,
`wcif.Load` (`api/internal/wcif`) drops the round row and keeps the group
rows via `leaves()`, tagging each with:

- `round_code`: `333-r1`, shared by every group of the round; **everything
  downstream clusters and compares on this**, not the raw `activityCode`.
- `group_number`, and the parent round's `round_name`.

A round-granularity row just has `group_number = NULL` and `round_code` = the
event+round part of its code. `api/fixtures/groups_demo.json` is a hand-built
two-stage group schedule the Go tests exercise.

## The regulation, and why we don't enforce it

WCA regs: when a round is split across parallel stages, every stage's groups
must start at the _exact same time_. The first design hard-blocked an advance
unless every sibling stage was ready to move together (one transactional
multi-room advance).

**We deliberately reversed this.** Now every room has its own independent
pointer and its own `Advance()`, zero cross-room validation. Sync-group
membership is purely informational; `SiblingStatus` (`api/internal/engine`)
gives the UI a soft "not yet in sync with Blue Stage" hint; nothing blocks.
Rationale: the gate added friction for a benefit that mostly guards a
schedule _data_ problem, better caught once at ingestion.

**Consequence:** simultaneous-start compliance is on the human operators
(press both stages' buttons together). It is *surfaced*, never enforced
(`engine/simultaneous.go`; parallel = same `round_code` + same scheduled
start on different rooms, so a round the schedule staggers never pairs):
live, `RoomView.parallel_started` tells a console another stage already
started the group it's about to start (amber, red + card urgent after
3 min; `ParallelWarning` in `AdminConsole`); post-comp, starts more than
`desyncThreshold` (3 min) apart are a review-only `desync` cleanup batch
(`slot:<code>:<unix>`: adjust the late click, or resolve with a note) and
the report's `non_simultaneous_starts` section (recorded times + notes,
printed, for the delegate report). Only each stage's *first* start in a
slot counts: a stage may have several groups scheduled at the same time. To bring the gate back, change
`engine.Advance` only: the sync-group data (`wcif.BuildSyncGroups`) already
exists and wouldn't change.

`SiblingStatus` is **group-aware**: it compares `round_code`, so two stages
running _different groups_ of the same round read as in sync. **Out of sync
means exactly one side has _started_ the round** (any of its activities for
that `round_code` is current/done): the started stage gets `waiting_on`, the
not-yet-started one `started_without_us`. Neither started (before the round)
or both started (even if one already finished and moved on) is in sync. A
stage still running an earlier round also gets `next_started` when a sibling
already started its _next_ round (it's running late). Shown on the console
only, never on the public display.

## The one safeguard: ingestion-time validation

`wcif.BuildSyncGroups` collapses each room's activities into per-`round_code`
**round instances** (round granularity: one activity each; group granularity:
that room's groups, instance start = first group's start), then clusters
those across rooms by `(round_code, start_time)` (start only, since
stages may finish at different times but must start together). Any
`round_code` that appears with different start times across rooms comes back
in the `[]Mismatch` slice (stored as that competition's
`competitions.schedule_errors`).

This caught a real issue in SwissNationals2026: `666-r1` starts 11:10 on Red
Stage, 11:35 on Blue Stage. **The console banner for it was deliberately
removed** at the organizer's request; the mismatches are still computed and
returned as `schedule_errors` in the API but nothing shows or gates on them.

## Go packages (`backend/internal`)

- `wcif`: ingestion. `Load` → per-room `ScheduledActivity` lists (plus
  `Ingested.Name`, the WCIF's human-readable competition name);
  `ParseActivityCode`; `RoundInstances`; `BuildSyncGroups` → `[]SyncGroup` +
  `[]Mismatch`. Pure, fully tested.
- `store`: the `Store` interface the engine depends on, plus plain domain
  types (including `Competition` / `CompetitionSummary`). Every method takes
  `competitionID string` as its first real argument. Keeps the engine
  testable with an in-memory fake (`internal/engine/fakestore_test.go`,
  keyed by `(competitionID, id)` just like Postgres).
- `engine`: the state machine + read model + report, every function scoped
  by `competitionID`. `Seed(ctx, s, ing, wcifPath)`: resets and reloads
  _only_ `ing.CompetitionID`'s own rows (`ResetCompetition`), never anyone
  else's. `Advance` / `Finish` / `Revert`:
  - `Advance(compID, roomID)`: pointer to next pending; marks the previous
    current done with `actual_end`, the new one current with `actual_start`.
  - `Finish(compID, roomID)`: current → done with a real `actual_end`,
    pointer cleared. This is what makes the end-of-comp report read as
    complete; without it a stage's last item stays `current` forever.
  - `Revert(compID, roomID)`, undoes whichever came last: an `Advance`
    (advanced item → pending, previous restored to current keeping its
    `actual_start`) or a `Finish` (finished item → current, `actual_end`
    cleared).
    Reverting a Finish also deletes the `day_end` it auto-marked, so "end
    of day" is undoable (`RoomView.can_revert` is true right after a Finish).
  - Timers: `ClearTimer` only sets `timer_hidden`, keeping
    `timer_started_at`; `ResumeTimer` un-hides it so it continues as if
    never cleared (`ActivityDTO.timer_resumable`).
  - `AdjustTimes(compID, id, start, end)`: manual correction of a
    running/finished activity's `actual_start`/`actual_end` (`mutate.go`).
  - `Reconcile(compID, ing)`: merges a fresh WCIF of the _same_
    competition, preserving actual-time state; `in_schedule=false` marks a
    done/current activity that left the schedule but stays for the report
    (`mutate.go`). Errors `ErrDifferentCompetition` if `ing.CompetitionID !=
compID`, `ErrCompetitionNotLoaded` if `compID` was never seeded.
  - `SiblingStatusOf`, `RoomViewOf`, `FullStateOf`: read model, all
    `(ctx, s, compID, ...)`. Group activities carry `group_label` ("Group 2
    of 4") + `round_name`; per-room `Counts`: `pending` counts only
    `in_schedule` activities, `done` every round that ran on the stage,
    even one that later left the schedule (so done/total stays consistent
    once a running round is dropped).
  - `ScheduleReport` / `ReportCSV` / `LogCSV`: planned-vs-actual export for
    one competition: per-activity start/end/duration deltas (positive =
    late) with a `day_number` (1-based competition day), per-room and
    overall summaries, and the advance/finish/revert/adjust operator log.
- `pg`: `store.Store` implemented over sqlc (`internal/pg/db`) + pgxpool;
  owns `WithTx` and the embedded migrations (`internal/pg/migrations`). The
  checked-in `internal/pg/db/*.go` is hand-maintained to match
  `sqlc generate` output; regenerate with `sqlc generate` from `backend/`
  (config `backend/sqlc.yaml`, queries `backend/internal/pg/query/
queries.sql`). sqlc infers the schema by parsing every migration file
  directly (not a schema dump): **DDL that must be visible to it (new
  columns, types) has to be a plain top-level statement, never inside a
  dynamic `EXECUTE`/`DO $$` block**, which sqlc's parser skips entirely; see
  `0006_competitions.sql`'s comments for where that bit and how it was fixed.
- `wca`: OAuth 2.0 (`AuthorizeURL`, `ExchangeCode`) + `Me`,
  `ManagedCompetitions` (needs `manage_competitions` scope),
  `SearchCompetitions` (public), `FetchPublicWCIF`. The schedule is ALWAYS
  the unauthenticated `/wcif/public`; the token only identifies the organizer.
- `httpx`: chi routes under `/api/competitions/{compID}/...`, a `hubSet`
  (one SSE `hub` per competition, created lazily, `sse.go`) broadcasting
  fresh `FullState` on every advance/finish/revert/setup/reconcile for that
  one competition, in-memory sessions + OAuth state.
- `seed`: parse a WCIF and (re)seed the store; cache the raw JSON under
  `wcif_cache/<id>.json`.
- `config`: env config (see below).

## API surface

Global (not competition-scoped): `GET /api/session` (login identity only) ·
`GET /api/competitions?q=` (remote WCA search / delegate list) ·
`GET /api/competitions/local` (every competition ever loaded on this
server, history + active, public) · `GET /login` → WCA ·
`GET /oauth/callback` · `GET /logout`.

Everything else lives under `/api/competitions/{compID}/...`:
`GET .../session` (identity + `is_operator` for _this_ competition) ·
`GET .../state` · `GET .../state/{roomID}` · `GET .../events` (SSE, one hub
per competition) · `POST .../rooms/{roomID}/{advance|finish|revert|
timer_start|timer_clear|day_end|day_start}` ·
`PATCH .../activities/{id}/times` · `POST .../activities/{id}/{resolve|unresolve}` ·
`PUT .../activities/{id}/note` ·
`PATCH .../rooms/{roomID}/day-mark` ·
`POST .../setup` [`?force=true`] · `POST .../reconcile` ·
`GET .../cleanup` · `POST .../wcif` (body = WCIF; PATCHed to WCA as the signed-in user, needs
`manage_competitions` scope, WCA does the authz; local board unchanged until
reconcile) · `GET .../report` ·
`GET .../report.csv` · `GET .../log.csv` · `GET .../wcif.json`.

**`PATCH .../activities/{id}/times`** `{actual_start, actual_end}`: correct
the recorded times when Advance/Finish was clicked late. Only a `current`
(start only) or `done` (start + end) activity; logs an `adjust` announcement.
404 unknown id, 409 otherwise.

A logistics block (lunch, ...) is never clicked, so it has no times; giving
it **both** start and end through this endpoint marks it `done` (the
cleanup below does this). `LatestDone` therefore filters `is_round`, so a
done lunch can never become Revert's "previous" activity.

**`GET .../cleanup`** (`engine.CleanupSuggestions`, `cleanup.go`):
read-only post-comp review of recorded times the clicks can't explain,
each with a proposed correction (`confidence` `high` = obvious operator
mistake, safe to bulk-apply; `low` = plausible guess; `""` = check by hand,
no suggestion). Rules, in order (later ones see earlier fixes): overlap
with the next item, timer started well after the advance, advanced >30 min
before the slot, left running across a lunch/dinner, late click then
skipped through (long item + seconds-long next: split by planned
durations), still seconds-long, fixed-length attempt (FMC/MBLD) far too
short, far over plan with nothing explaining it; finally breaks get times
from the gap between rounds. Parallel stages' groups (same `round_code` +
scheduled start) are the preferred reference. Nothing is written: the
report page's "Data cleanup" panel applies a suggestion via
`PATCH .../times`, so it is logged as `adjust`. An activity with an
`adjust` in the log is never flagged "overlong"/"impossible" again (a
human set those times); `POST .../activities/{id}/resolve` logs a
`resolve` action (allowed by the action constraint in `0002`, the ONE place it may be defined: migrations re-run every boot, see `pg.TestActionConstraint`), keeping its recorded times: it moves
from `suggestions` to the response's `resolved` list (with `resolved_at`
and what the rules still say, never suggested times), shown in the
panel's "Resolved" tab. `.../unresolve` reopens it; the latest of
the two in the log wins.

**Round smoothing** (rule 7, `round_overrun`): a round's last group on a
stage ran ≥15 min over and ≥3× the other groups' typical overrun, with
contiguous group clicks, no note and no adjust on that last group: the
delay may be late group-to-group clicks piled onto it. The stage's outer
span is kept and the inner boundaries move onto an *independent* parallel
stage's group starts if one aligns, else proportional to planned lengths.
A stage whose clicks are within 10 s of ours is a **mirror** (one operator
driving both, as at SwissNationals): no evidence either way, smoothed with
us. An independent stage whose last group also ran long means a real
delay: no suggestion. Always `low`, and the whole round across mirrored
stages shares a `batch` (`round:<code>`): the panel groups it under one
row and applies/resolves/reopens it as one; one resolved member resolves
the batch, so half a round can never be re-timed. Earlier fixes inside
the round merge into it.

The report has a **Rounds / Groups** switch (`ReportView`, frontend
only): "rounds" folds each stage's groups of a round into one line (first
group start → last group end, so piled-up group delays wash out),
expandable per round. A second switch, **Table / Timeline**, swaps the
per-stage tables for `components/Timeline.tsx` (also frontend only, drawn
from the same report data, no chart library): one day at a time, one lane
per stage, planned outline over actual bar coloured by start delay
(≤5 / ≤15 / more), breaks hatched (derived copies faded), red bands where a
`non_simultaneous_starts` slot's stages started apart, a "now" line while
the competition runs. Rounds/Groups applies to it too (shared
`linesOf` in `lib/reportLines.ts`). Clicking a block opens its lines below
in the same `ActivityTable` (adjust / note). Printing it prints every day,
one per page. The log matches on
`activity_id`, not code (lunch has the same code every day).

**Breaks are venue-wide but stored in one room** (`breaks.go`): the WCIF
puts lunch (and e.g. the side event after it) in the main stage only.
`breakFills` derives, per stage, the span from its last round before the
break to its first round after, for stages that resume with the first
round anywhere (a side room idle until 16:30 didn't "have lunch").
The cleanup times the stored row from its own stage; the report adds a
`derived: true` copy on every other stage (not stored, not adjustable,
follows corrections to the rounds around it; also a `derived` CSV column).
Stats only count rounds, so breaks never skew them. Live, too: the
console/TV "next other" (`nextOtherOf`) takes the earlier of the room's own
next logistics block and `store.NextBreak` (next lunch/dinner in ANY room;
its SQL code list must match `engine.breakCodes`), so every stage
announces lunch -- but only a stage whose next round is the same local day
(an idle side room doesn't announce a day it isn't running).

**`PUT .../activities/{id}/note`** `{note}`: a free-text note on one
schedule line, e.g. why it ran late (`engine.SetNote`, max 500 chars,
blank deletes; any status). Stored in `activity_notes` (migration `0010`,
its own table so `SELECT * FROM activities` stays untouched; cascades with
the activity) with who/when; shown under the line in the report (also on
derived break copies) and as the CSV's last column. Live, the console
(`components/StageNotes.tsx`) notes the current item or `RoomView.previous`
(the stage's last finished round, always populated now); both carry
`ActivityDTO.note`, and saving broadcasts state. The TV never shows notes. Tested against
`fixtures/activities_export.csv`, a real post-comp `activities` dump.

**`POST .../reconcile`**: re-pull _that_ competition's public WCIF and
merge a delegate's mid-competition schedule edits (reordered rounds,
added/removed groups or rounds) **without wiping actual-time state**
(`engine.Reconcile`): existing activities (matched by WCIF id) get their
schedule fields updated (except that one already started keeps its
room: it ran there, and moving a running one would leave two current
activities on the new stage); new ones are inserted `pending`; removed
`pending` ones are deleted (their operator-log rows survive: each
`announcements` row carries the activity's code/name as logged); removed `done`/`current` ones get `in_schedule=false` and
stay for the report. Sync groups + the `competitions` row are rebuilt, room
pointers re-derived. A WCIF for a different `competition_id` than the URL →
409 (use `/setup` instead, that loads/replaces a _different_ `compID`'s own
data and never touches this one's). This is the safe alternative to
`/setup` during a live comp.

**Mutations** (`POST .../rooms/*`, `PATCH .../times`, `.../setup`,
`.../reconcile`) return **409** when: nothing to advance/finish/revert; the
request's `expected_current_id` no longer matches (optimistic concurrency:
another device moved the stage first; the web client sends the current
activity id, 0 for none); or `.../setup` without `?force=true` while that
competition is underway (any activity not `pending`): the swap deletes and
reloads _that one competition's_ rows (cascaded via FK from `competitions`),
never another competition's; `.../reconcile` doesn't even do that much.

**Authorization** (only when WCA login is configured, dev/LAN mode is
open): **401** with no session; **403** unless the user is a
**(trainee-)delegate** of the relevant competition. "Delegate" = a
`persons[].role` of `delegate`/`trainee-delegate` in the WCIF;
**organizers are deliberately excluded**. `wcif.Load` extracts those user
ids into `Ingested.OperatorWCAUserIDs` → that competition's
`competitions.authorized_user_ids`; `httpx.isOperator(ctx, sess, compID)`
checks the session's `user.id` against it. `.../rooms/*` checks the `compID`
in the URL; `.../setup` checks the competition being loaded (so you can only
load comps you delegate; loading a _new_ competition never requires being
a delegate of whatever else happens to be loaded). A WCIF that carries no
delegate roles is treated permissively (any signed-in user); use
`ALLOWED_WCA_IDS` to lock it down. `GET /api/competitions` (no compID, the
remote search) is delegate-scoped too: it returns only comps where the
caller is a (trainee-)delegate (`wca.MyDelegatedCompetitions`), `?q=` just
filters that set. `GET /api/competitions/local` (the local history/active
listing) is public, like every other read.

## Config (env, read by the Go API)

- `DATABASE_URL` (required), `ADDR` (`:8080`).
- `PUBLIC_URL` (this API's external URL), `WEB_URL` (the Next app's URL,
  where login redirects land).
- `WCA_CLIENT_ID` / `WCA_CLIENT_SECRET`: enable "Log in with WCA". Register
  an app at `{WCA_ORIGIN}/oauth/applications` with redirect URI
  **`{WEB_URL}/oauth/callback`** and set `WCA_REDIRECT_URI` to the same
  value. `WCA_ORIGIN` (prod default; staging for testing), `WCA_SCOPE`
  (`public`).
- `SESSION_SECRET`: HMAC key for the signed session + OAuth-state cookies
  (stateless; no session table). Set a stable value (`openssl rand -hex 32`)
  so logins survive a restart; a random one is generated + logged if unset.
- `ALLOWED_WCA_IDS`: comma-separated operators always authorized regardless
  of the competition's delegate list. A numeric entry matches the WCA user
  id, an alphanumeric one the WCA id (`2017GUNT01`).
- `BOOTSTRAP_WCIF`: optional WCIF file to seed a genuinely empty DB from (no
  competition ever loaded), a true first-run convenience only; Postgres
  already persists every competition across restarts, so this is not a
  "reseed on every boot" like the old single-tenant design. Otherwise the
  API starts empty and waits for someone to load a competition from the web
  app.
- `LOG_LEVEL` (`info`) / `LOG_FORMAT` (`text` | `json`): `log/slog`. Every
  request logs one `http` line (SSE + health excluded); mutations also log a
  semantic line (`stage action`, `time adjusted`, `competition loaded`,
  `schedule reconciled`, `wca login`) with an `actor`.
- Web: `API_URL` (server-side only).

When WCA login is configured, `POST .../rooms/*` and `.../setup` require a
session; otherwise (dev/LAN mode) they're open. Reads are always open: put
an auth proxy in front of `/{compId}/admin` if that matters. `cmd/server`
imports `time/tzdata` so venue-local times work without system tzdata.

## Assignments (who is on each group)

`persons[].assignments` in the WCIF is now ingested. `wcif.displayRole`
keeps only `competitor`, `staff-scrambler` (→ `scrambler`) and
`staff-runner` (→ `runner`): **judges are dropped at ingestion**, so
nothing downstream can leak them. Rows land in the `assignments` table
(`activity_id`, `person_name`, `role`, `station`), keyed per schedule
activity id, and are rebuilt wholesale on every `Seed` / `Reconcile`
(derived data, like sync groups, never migrated in place).

`RoomView.assignments` is populated for the room's _current_ activity only
(`assignmentsOf`), and is `null` when that activity has no assignments: the
real SwissNationals export schedules at round granularity with no
assignments at all, so treat the whole feature as an optional enhancement
that simply renders nothing when absent. The TV `StageDisplay` shows the
competitor list (with station numbers) plus scramble/run crew; the console
does not surface assignments.

## Not yet designed

- No delete/archive endpoint for a competition: history is kept forever by
  design (see "Multi-competition support"); deleting one's data would be a
  cheap addition if ever needed, just not built.
- Multi-venue: `wcif.Load` still takes `venues[0]` only.
- SSE reconnect just refetches full state after a 2s delay: no backoff cap
  or missed-event replay. Fine for a comp-hall LAN. `useLiveState` also
  does one plain `GET .../state` up front, so pages fill in immediately
  and still load where the event stream is blocked. `FullState` and the
  report carry `competition_name` for headers.
- Per-competitor cross-room lookup ("where is Jane now?"): assignments are
  stored per activity, not indexed by person.
