# WCA round announcement system — design brief

Context for picking this project up in Claude Code. This summarizes decisions
that aren't obvious from the code and are easy to accidentally reverse. The
domain reasoning was worked out against real schedules (SwissNationals2026,
SwisscubingCupIV2026, ResoLucens2026).

## What this is

Pulls a WCA competition's schedule (public WCIF API), shows "what's happening
now" per room/stage on a public web app, and lets an organizer manually
advance that state — the schedule is a plan, not ground truth, since comps
run early/late constantly. The organizer's click is authoritative; nothing
auto-advances on clock time. At the end it produces a planned-vs-actual
report.

## Stack & layout

- `api/` — Go service: **chi** router, **sqlc** + **pgx/v5** over Postgres,
  SSE for live updates, WCA OAuth. This is the only place domain logic lives.
- `web/` — **Next.js 15 App Router** + Tailwind. Every browser request goes
  through `web/app/api/**` route handlers that **proxy** to the Go API and
  relay cookies, so the session cookie lives on the web origin and the Go
  service can stay private.
- `compose.yaml` — `docker compose up -d db` for just Postgres (dev), or
  `docker compose --profile full up --build` (`make up`) for db + api + web
  all containerised (`api/Dockerfile` distroless-static, `web/Dockerfile`
  Next standalone; root `.env` feeds WCA secrets in). `Makefile` — `make db
  api web` / `make test` / `make up down logs`.

The Go module path is `wcaannounce`. Run tests with `cd api && go test ./...`
(the engine + wcif packages are covered against an in-memory fake store — no
DB needed). `web`: `pnpm typecheck` / `pnpm build`.

## Data source

```
GET https://www.worldcubeassociation.org/api/v0/competitions/{compId}/wcif/public
```

No auth. Schedule shape: `schedule.venues[].rooms[].activities[]`, each with
`startTime`/`endTime` (UTC) and an `activityCode` (`333-r1`, `333-r1-g2`,
`333mbf-r1-a1`, `other-lunch`). Timestamps are UTC; the venue carries an IANA
`timezone` — always convert for display, never show raw `Z` times.

**`activityCode` is not a unique key.** The same code can appear in multiple
rooms at the same time (a round split across stages). The WCIF `id` is the
real key; the schema uses WCIF ids directly for `rooms.id` / `activities.id`.

### Groups

`childActivities` (WCA "groups" under a round) may be empty (round
granularity) or populated (group granularity). **Both are fully supported and
run through identical code paths.** When a round carries `childActivities`,
`wcif.Load` (`api/internal/wcif`) drops the round row and keeps the group
rows via `leaves()`, tagging each with:

- `round_code` — `333-r1`, shared by every group of the round; **everything
  downstream clusters and compares on this**, not the raw `activityCode`.
- `group_number`, and the parent round's `round_name`.

A round-granularity row just has `group_number = NULL` and `round_code` = the
event+round part of its code. `api/fixtures/groups_demo.json` is a hand-built
two-stage group schedule the Go tests exercise.

## The regulation, and why we don't enforce it

WCA regs: when a round is split across parallel stages, every stage's groups
must start at the *exact same time*. The first design hard-blocked an advance
unless every sibling stage was ready to move together (one transactional
multi-room advance).

**We deliberately reversed this.** Now every room has its own independent
pointer and its own `Advance()`, zero cross-room validation. Sync-group
membership is purely informational — `SiblingStatus` (`api/internal/engine`)
gives the UI a soft "not yet in sync with Blue Stage" hint; nothing blocks.
Rationale: the gate added friction for a benefit that mostly guards a
schedule *data* problem, better caught once at ingestion.

**Consequence:** simultaneous-start compliance is on the human operators
(press both stages' buttons together). To bring the gate back, change
`engine.Advance` only — the sync-group data (`wcif.BuildSyncGroups`) already
exists and wouldn't change.

`SiblingStatus` is **group-aware**: it compares `round_code`, so two stages
running *different groups* of the same round read as in sync.

## The one safeguard: ingestion-time validation

`wcif.BuildSyncGroups` collapses each room's activities into per-`round_code`
**round instances** (round granularity: one activity each; group granularity:
that room's groups, instance start = first group's start), then clusters
those across rooms by `(round_code, start_time)` — **start only**, since
stages may finish at different times but must start together. Any
`round_code` that appears with different start times across rooms comes back
in the `[]Mismatch` slice (stored as `meta.schedule_errors`).

This caught a real issue in SwissNationals2026: `666-r1` starts 11:10 on Red
Stage, 11:35 on Blue Stage. **Treat a non-empty schedule-errors list as a
hard pre-competition gate** — the console shows it as a persistent banner;
someone must fix the source schedule or accept the mismatch before going
live. Because the two starts differ, that round never links into one sync
group, so the runtime `SiblingStatus` hint won't fire for it either — the
ingestion report is the only place it surfaces.

## Go packages (`api/internal`)

- `wcif` — ingestion. `Load` → per-room `ScheduledActivity` lists;
  `ParseActivityCode`; `RoundInstances`; `BuildSyncGroups` → `[]SyncGroup` +
  `[]Mismatch`. Pure, fully tested.
- `store` — the `Store` interface the engine depends on, plus plain domain
  types. Keeps the engine testable with an in-memory fake.
- `engine` — the state machine + read model + report. `Seed` (wipe + reload
  from a WCIF). `Advance` / `Finish` / `Revert`:
  - `Advance(roomID)` — pointer to next pending; marks the previous current
    done with `actual_end`, the new one current with `actual_start`.
  - `Finish(roomID)` — current → done with a real `actual_end`, pointer
    cleared. This is what makes the end-of-comp report read as complete;
    without it a stage's last item stays `current` forever.
  - `Revert(roomID)` — undoes whichever came last: an `Advance` (advanced
    item → pending, previous restored to current keeping its `actual_start`)
    or a `Finish` (finished item → current, `actual_end` cleared).
  - `AdjustTimes(id, start, end)` — manual correction of a running/finished
    activity's `actual_start`/`actual_end` (`mutate.go`).
  - `Reconcile(ing)` — merges a fresh WCIF of the *same* competition,
    preserving actual-time state; `in_schedule=false` marks a done/current
    activity that left the schedule but stays for the report (`mutate.go`).
  - `SiblingStatusOf`, `RoomViewOf`, `FullStateOf` — read model. Group
    activities carry `group_label` ("Group 2 of 4") + `round_name`; per-room
    `Counts` only count `in_schedule` activities.
  - `ScheduleReport` / `ReportCSV` / `LogCSV` — planned-vs-actual export:
    per-activity start/end/duration deltas (positive = late) with a
    `day_number` (1-based competition day), per-room and overall summaries,
    and the advance/finish/revert/adjust operator log.
- `pg` — `store.Store` implemented over sqlc (`internal/pg/db`) + pgxpool;
  owns `WithTx` and the embedded migrations (`internal/pg/migrations`). The
  checked-in `internal/pg/db/*.go` is hand-maintained to match
  `sqlc generate` output — regenerate with `make sqlc` (config `api/sqlc.yaml`,
  queries `api/internal/pg/query/queries.sql`).
- `wca` — OAuth 2.0 (`AuthorizeURL`, `ExchangeCode`) + `Me`,
  `ManagedCompetitions` (needs `manage_competitions` scope),
  `SearchCompetitions` (public), `FetchPublicWCIF`. The schedule is ALWAYS
  the unauthenticated `/wcif/public`; the token only identifies the organizer.
- `httpx` — chi routes, the SSE hub (broadcasts fresh `FullState` on every
  advance/finish/revert and competition swap), in-memory sessions + OAuth
  state.
- `seed` — parse a WCIF and (re)seed the store; cache the raw JSON under
  `wcif_cache/<id>.json`.
- `config` — env config (see below).

## API surface

`GET /api/state` · `GET /api/state/{roomID}` · `GET /api/events` (SSE) ·
`POST /api/rooms/{roomID}/{advance|finish|revert}` ·
`PATCH /api/activities/{id}/times` · `GET /api/session` ·
`GET /api/competitions?q=` · `POST /api/setup {competition_id}` [`?force=true`] ·
`POST /api/reconcile` · `GET /api/report` · `GET /api/report.csv` ·
`GET /api/log.csv` · `GET /login` → WCA · `GET /oauth/callback` · `GET /logout`.

**`PATCH /api/activities/{id}/times`** `{actual_start, actual_end}` — correct
the recorded times when Advance/Finish was clicked late. Only a `current`
(start only) or `done` (start + end) activity; logs an `adjust` announcement.
404 unknown id, 409 otherwise.

**`POST /api/reconcile`** — re-pull the *loaded* competition's public WCIF
and merge a delegate's mid-competition schedule edits (reordered rounds,
added/removed groups or rounds) **without wiping actual-time state**
(`engine.Reconcile`): existing activities (matched by WCIF id) get their
schedule fields updated; new ones are inserted `pending`; removed `pending`
ones are deleted; removed `done`/`current` ones get `in_schedule=false` and
stay for the report. Sync groups + `meta` are rebuilt, room pointers
re-derived. Different `competition_id` → 409 (use `/api/setup`). This is the
safe alternative to `/api/setup` during a live comp.

**Mutations** (`POST /api/rooms/*`, `PATCH .../times`, `/api/setup`,
`/api/reconcile`) return **409** when: nothing to advance/finish/revert; the
request's `expected_current_id` no longer matches (optimistic concurrency —
another device moved the stage first; the web client sends the current
activity id, 0 for none); or `/api/setup` without `?force=true` while a
competition is underway (any activity not `pending`) — the swap TRUNCATEs
everything, `/api/reconcile` does not.

**Authorization** (only when WCA login is configured — dev/LAN mode is
open): **401** with no session; **403** unless the user is a
**(trainee-)delegate** of the relevant competition. "Delegate" = a
`persons[].role` of `delegate`/`trainee-delegate` in the WCIF —
**organizers are deliberately excluded**. `wcif.Load` extracts those user
ids into `Ingested.OperatorWCAUserIDs` → `meta.authorized_user_ids`;
`httpx.isOperator` checks the session's `user.id` against it. `/api/rooms/*`
checks the *loaded* competition; `/api/setup` checks the competition being
loaded (so you can only load comps you delegate). A WCIF that carries no
delegate roles is treated permissively (any signed-in user) — use
`ALLOWED_WCA_IDS` to lock it down. `/api/competitions` is delegate-scoped
too: it returns only comps where the caller is a (trainee-)delegate
(`wca.MyDelegatedCompetitions`), `?q=` just filters that set.

## Config (env, read by the Go API)

- `DATABASE_URL` (required), `ADDR` (`:8080`).
- `PUBLIC_URL` (this API's external URL), `WEB_URL` (the Next app's URL,
  where login redirects land).
- `WCA_CLIENT_ID` / `WCA_CLIENT_SECRET` — enable "Log in with WCA". Register
  an app at `{WCA_ORIGIN}/oauth/applications` with redirect URI
  **`{WEB_URL}/oauth/callback`** and set `WCA_REDIRECT_URI` to the same
  value. `WCA_ORIGIN` (prod default; staging for testing), `WCA_SCOPE`
  (`public`).
- `SESSION_SECRET` — HMAC key for the signed session + OAuth-state cookies
  (stateless; no session table). Set a stable value (`openssl rand -hex 32`)
  so logins survive a restart; a random one is generated + logged if unset.
- `ALLOWED_WCA_IDS` — comma-separated operators always authorized regardless
  of the competition's delegate list. A numeric entry matches the WCA user
  id, an alphanumeric one the WCA id (`2017GUNT01`).
- `BOOTSTRAP_WCIF` — optional WCIF file to seed a fresh DB from. Otherwise
  the API starts empty and waits for `/setup` (or re-seeds from the last
  cached WCIF recorded in `meta.wcif_path`).
- `LOG_LEVEL` (`info`) / `LOG_FORMAT` (`text` | `json`) — `log/slog`. Every
  request logs one `http` line (SSE + health excluded); mutations also log a
  semantic line (`stage action`, `time adjusted`, `competition loaded`,
  `schedule reconciled`, `wca login`) with an `actor`.
- Web: `API_URL` (server-side only).

When WCA login is configured, `POST /api/rooms/*` and `/api/setup` require a
session; otherwise (dev/LAN mode) they're open. Reads are always open — put
an auth proxy in front of `/admin` if that matters. `cmd/server` imports
`time/tzdata` so venue-local times work without system tzdata.

## Assignments (who is on each group)

`persons[].assignments` in the WCIF is now ingested. `wcif.displayRole`
keeps only `competitor`, `staff-scrambler` (→ `scrambler`) and
`staff-runner` (→ `runner`) — **judges are dropped at ingestion**, so
nothing downstream can leak them. Rows land in the `assignments` table
(`activity_id`, `person_name`, `role`, `station`), keyed per schedule
activity id, and are rebuilt wholesale on every `Seed` / `Reconcile`
(derived data, like sync groups — never migrated in place).

`RoomView.assignments` is populated for the room's *current* activity only
(`assignmentsOf`), and is `null` when that activity has no assignments —
the real SwissNationals export schedules at round granularity with no
assignments at all, so treat the whole feature as an optional enhancement
that simply renders nothing when absent. The TV `StageDisplay` shows the
competitor list (with station numbers) plus scramble/run crew; the console
does not surface assignments.

## Not yet designed

- Multi-venue: `wcif.Load` still takes `venues[0]` only.
- SSE reconnect just refetches full state after a 2s delay — no backoff cap
  or missed-event replay. Fine for a comp-hall LAN.
- Per-competitor cross-room lookup ("where is Jane now?") — assignments are
  stored per activity, not indexed by person.
