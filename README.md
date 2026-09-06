# WCA round announcement system

Live "what's on now" per stage for a WCA competition, an organizer console to
advance the schedule by hand, and an end-of-competition planned-vs-actual
export.

- **`api/`** — Go service (chi · sqlc · pgx/Postgres · SSE · WCA OAuth)
- **`web/`** — Next.js 15 App Router + Tailwind, proxying to the API

See [`CLAUDE.md`](./CLAUDE.md) for the design rationale (why there is no
cross-stage advance gate; how group- vs round-granularity schedules are
unified on `round_code`; the ingestion-time schedule-error gate).

## Run it all in containers

```sh
cp .env.example .env      # optional -- fill in WCA_CLIENT_ID/SECRET for login
docker compose --profile full up --build -d   # db + api + web  (make up)
```

API on `:8080`, web on `:3000`. `make down` / `make logs`.

## Or run from source

```sh
# 1. Postgres (compose.yaml). If host port 5432 is taken: PG_PORT=5433 docker compose up -d db
docker compose up -d db
export DATABASE_URL='postgres://wca:wca@localhost:5432/wca?sslmode=disable'

# 2. API  (migrations run on boot; starts empty until you pick a competition)
cd api && go run ./cmd/server            # :8080  (or: direnv allow && go run ./cmd/server)

# 3. Web
cd web && cp .env.example .env.local && pnpm install && pnpm dev   # :3000
```

`api/.envrc` (direnv) carries all the backend config; the repo-root `.envrc`
holds just the WCA OAuth secrets and is inherited via `source_up`.

Open <http://localhost:3000/setup>, load a competition by ID (e.g.
`SwissNationals2024`), then:

- `/` — stage list
- `/display/{roomId}` — public TV view for one stage
- `/admin` — organizer console (Advance / Finish / Revert per stage)
- `/report` — planned vs actual, with CSV downloads

`make dev` runs all three together.

## Loading a competition

`/setup` pulls the **public** WCIF for a competition id and re-seeds the DB
live (broadcast to every display). To also get "Log in with WCA" and the
"competitions I manage" list, register an OAuth app at
`https://www.worldcubeassociation.org/oauth/applications` with redirect URI
`http://localhost:3000/oauth/callback`, then set on the API:

```sh
export WCA_CLIENT_ID=... WCA_CLIENT_SECRET=...
export WCA_REDIRECT_URI=http://localhost:3000/oauth/callback
export WEB_URL=http://localhost:3000
```

To seed a fixed competition on boot without the UI: `BOOTSTRAP_WCIF=/path/to/wcif.json`.

## End-of-competition report

Once each stage's last item is over, hit **Finish stage** on the console for
it (this stamps a real end time). Then `/report` shows per-activity start /
end / duration deltas (positive = late), per-stage and overall summaries, and
the operator action log. `GET /api/report.csv` and `/api/log.csv` download
the CSVs. The report still generates mid-competition — it just flags itself
provisional.

## Tests

```sh
cd api && go test ./...     # engine + wcif, against an in-memory fake store
cd web && pnpm typecheck && pnpm build
```

## Regenerating sqlc

`api/internal/pg/db/*.go` is checked in and hand-maintained to match sqlc's
pgx/v5 output. `make sqlc` (or `sqlc generate` from `api/`) regenerates it
from `api/internal/pg/query/queries.sql`.
