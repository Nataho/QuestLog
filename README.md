# QuestLog

A multi-user, self-hosted student planner that runs as a single Go binary on [Homedroid](https://github.com/sudiptacmd/homedroid) (Alpine ARM64) behind Tailscale Funnel. It turns coursework into a light quest theme — Campaigns, Quests, Objectives, Guilds, and a Timetable — while keeping every table, struct, and route plain and maintainable.

## What it does

- **Quest Board** (`/`): today's date, a collapsible **Overdue Quests** strip with one-click **Reclaim for Today**, up to four **Campaigns**, **Active Quests** beside **Cleared Today**, the week's **Timetable** with an `.ics` export, and **Upcoming Quests** for the next 14 days.
- **Campaigns** (`/projects`): group big projects, attach Guilds that their quests inherit, track average completion and `X/Y quests cleared`, archive or delete.
- **Quests** (`/tasks`): filterable Quest Log (Guild, Campaign, status, overdue, text search), full editor with sanitized Markdown notes, dates, Campaign, Guilds, and **Objectives**.
- **Objectives**: a quest with objectives is cleared exactly when every objective is done (`PATCH /api/stages/{id}` with an explicit `is_done`). Deleting the last unchecked objective auto-clears the quest. Quests without objectives use a plain checkbox (`PATCH /api/tasks/{id}/complete` with explicit `completed`).
- **Repeating Quests**: set **Repeat** to **Daily** (defaults to every day of the week; uncheck any days you want to skip) or **Weekly** (defaults to the start day's weekday; pick one or more days), with an optional **Repeat until** date. Each matching day gets a fresh occurrence with its own copy of the campaign, guilds, notes and unchecked objectives, so completing today's copy moves it to **Cleared Today** while past completions stay in history. Repeating series are listed under **Quests → Repeating Quests**; a background ticker (plus login and template saves) generates each day's occurrence without mutating on GET.
- **Guilds** (`/subjects`): subjects with nine curated color swatches, shown only as dots or stripes; archive, edit, delete, and per-Guild overviews.
- **Timetable** (`/schedule`): recurring class blocks with term dates (defaults come from Outpost Settings), overlap warnings, side-by-side lanes for colliding classes, a mobile day-selector agenda, and Google Calendar-ready exports.
- **Outpost Settings** (`/settings`): IANA timezone, default term start/end, password change, JSON backup download, an admin-only **Guild Invites** manager, and per-user **Appearance** theming.
- **Appearance** (`/settings/appearance`): the same three-colour theme system as Trackpocket — Main 60% / Accent 30% / Action 10% — with six presets (Emerald Ledger default, Midnight Cobalt, Oxblood Brass, Forest Clay, Graphite Lime, Parchment Teal), custom colour pickers, live preview, automatic contrast-derived surfaces and light/dark modes.
- **`.ics` exports**: `/export/schedule.ics` and `/export/deadlines.ics` with strict RFC 5545 CRLF endings, no `VALARM`/`COLOR`/`CATEGORIES`, and UIDs stable across re-imports.
- **Invite-only accounts**: Argon2id password hashes, SQLite-backed sessions (`HttpOnly`, `SameSite=Lax`, `Secure` on HTTPS), per-username and global login throttles, cross-origin protection, CSP and security headers.
- **Single binary**: templates, static assets and SQL migrations are embedded; the only runtime state is one SQLite file.

## Stack

- Go 1.26+ stdlib `net/http.ServeMux`, `html/template`, `embed`, `time/tzdata`
- SQLite via `modernc.org/sqlite` (pure Go, `CGO_ENABLED=0`; `modernc.org/libc` pinned to the version `sqlite` requires)
- `github.com/alexedwards/argon2id` + `github.com/alexedwards/scs/v2`
- `github.com/yuin/goldmark` + `github.com/microcosm-cc/bluemonday`
- `github.com/arran4/golang-ical`

## Run locally

Requires Go 1.26 or newer.

```bash
# 1. Create the first Guild Invite (prints a code and exits)
go run . -create-invite
# or: CREATE_INVITE=1 go run .

# 2. Start QuestLog
go run .
```

Open <http://localhost:8080>, register with the invite code, and you're in. The first registered account becomes admin and can create more Guild Invites from **Outpost Settings**. Registration is never open: every signup needs an unused, unexpired invite code.

Useful commands:

```bash
go test ./...                 # unit, HTTP, ICS and ownership tests
go vet ./...                  # static checks
go build -o questlog .        # native binary
```

## Environment and flags

| Setting | Default | Purpose |
| :--- | :--- | :--- |
| `PORT` | `8080` | HTTP listen port |
| `DB_PATH` | `./data/questlog.db` | SQLite file (WAL). Parent directories are created automatically |
| `PUBLIC_URL` | — | Optional public HTTPS origin (Tailscale Funnel or reverse proxy), e.g. `https://questlog.example.ts.net`. Requests for that host are treated as HTTPS (`Secure` cookies + HSTS) and the origin is trusted by cross-origin protection. Local access via `http://homedroid:4321`, `http://localhost:4321`, or the phone IP works without it |
| `BASE_URL` | — | Legacy alias for the same trusted-origin setting (e.g. `http://homedroid:4321` when a reverse proxy fronts it). It no longer forces `Secure` cookies globally |
| `SECURE_COOKIES` | per-request | `true`/`false` override for the session cookie's `Secure` flag. Unset = `Secure` only when the request actually arrived over HTTPS (TLS, `X-Forwarded-Proto: https`, or the `PUBLIC_URL` host) |
| `CREATE_INVITE` | — | `1`/`true` prints a fresh Guild Invite and exits (same as `-create-invite`) |
| `ARGON2_MEMORY_KB` | `65536` | Argon2id memory cost in KiB; lower it if the phone CPU/RAM struggles |
| `ARGON2_ITERATIONS` | `3` | Argon2id iterations |
| `-create-invite` | — | Print a new Guild Invite and exit. `-invite-uses` (default 1) and `-invite-days` (default 7, `0` = never expires) tune it |
| `-backup <path>` | — | Write a consistent SQLite snapshot with `VACUUM INTO` and exit |

Copy `.env.example` for a starter file. Nothing loads `.env` automatically; export the variables or pass them in Homedroid.

## How quests land on the board

- **Today** is computed in the user's IANA timezone (fallback UTC). `Cleared Today` filters `completed_at` between local midnight and the next local midnight converted to UTC.
- **Overdue**: incomplete quests with `due_date < today` or `scheduled_date < today`.
- **Active**: incomplete, not overdue, where `scheduled_date == today` or (`scheduled_date` is empty and `due_date == today`). Ordered by due date (undated last), then sort order.
- **Cleared Today**: `completed_at` inside today's UTC bounds, newest first.
- **Upcoming**: incomplete, not overdue, scheduled (or due, when unscheduled) within the next 14 days; the board shows at most 15 with a link to `/tasks`.
- Buckets are mutually exclusive: Overdue takes precedence, so no quest appears twice.
- **Effective Guilds** for a quest are its own Guild tags plus those of its Campaign. Inherited tags render as dashed pills with a `↳` mark and can only be changed by editing the Campaign.
- **Campaign progress** averages quest completion: staged quests contribute `done/total`, zero-objective quests contribute `1` when cleared and `0` otherwise.

## Google Calendar exports

- `GET /export/schedule.ics` — **QuestLog Classes**. Each block's `DTSTART` snaps forward to the first real date on or after `term_start` matching its weekdays, `RRULE:FREQ=WEEKLY;BYDAY=...;UNTIL=<term_end 23:59:59 in the user's timezone as UTC>`.
- `GET /export/deadlines.ics` — **QuestLog Deadlines**. All-day events for incomplete quests with a due date; `DTEND` is the day after the due date. Descriptions list all Guild codes, the Campaign title, and `Progress: X/Y objectives`.

Import each into a **dedicated secondary calendar** using desktop Google Calendar → **Settings → Import & export**. That way a dropped class or moved deadline can be cleanly wiped and re-imported (the UIDs stay stable per block/quest and user).

## Deploy on Homedroid

1. Build a static Linux ARM64 binary (no CGO, no libc dependency):

   ```bash
   CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o questlog .
   ```

2. Create a Homedroid Git deployment. `.homedroid/pipeline.json` runs `go test ./...` before startup; a failing test stops the deploy and keeps the previous version running.
3. Keep the database **outside the checkout**, because redeploys run `git clean -fdx` inside the deployment directory:

   ```bash
   DB_PATH=/srv/questlog-data/questlog.db
   PORT=<port assigned by Homedroid>
   # Only once Funnel/reverse-proxy HTTPS is configured (use the real hostname):
   # PUBLIC_URL=https://<your-funnel-host>.ts.net
   ```

   Leave URL settings out for local access: `http://homedroid:<port>`, `http://localhost:<port>`, and `http://<phone-ip>:<port>` all work. Session cookies are marked `Secure` only on requests that actually arrive over HTTPS, so the same deployment serves local HTTP and Funnel HTTPS side by side.

4. Run `./questlog` as the start command (with the Go toolchain available in the Alpine image if Homedroid builds from source; otherwise ship the prebuilt binary).
5. Bootstrap the first invite on the phone: `DB_PATH=/srv/questlog-data/questlog.db ./questlog -create-invite` (or set `CREATE_INVITE=1` for one start, which prints the code to the service log and exits).
6. Put the deployment behind **Tailscale Funnel** only; QuestLog is not hardened for a plain public internet port. When Funnel is forwarding to the app port, set `PUBLIC_URL` to the real `https://…` hostname and restart.

**Push webhook:** Homedroid's deploy webhook is `POST /hooks/github/<app>` with `Content-Type: application/json`, verified through the `X-Hub-Signature-256` header and the configured webhook secret, accepting `push` events only. Configure it in the Homedroid deployment settings — QuestLog itself does not implement the hook.

**Migrations** are embedded and run automatically at startup before HTTP starts, tracked in `schema_migrations`.

### Backups

- Per-user: **Outpost Settings → Download JSON Backup** (`GET /settings/export.json`) exports that user's guilds, campaigns, quests with objectives, schedule blocks, and theme. It never includes password hashes.
- Whole database: snapshot with `VACUUM INTO` (never plain `cp` in WAL mode). QuestLog includes a convenience flag:

  ```bash
  /srv/questlog-data/questlog -backup /srv/questlog-data/backups/backup-$(date +%F).db
  ```

  This runs `VACUUM INTO '<path>'` against `DB_PATH` and refuses to overwrite an existing file. A cron entry on Homedroid or the phone can run it daily.

## Security model

- Invite-only registration with atomic use counting inside a write transaction.
- Passwords hashed with Argon2id; session tokens live in the `sessions` table and are rotated on login.
- State changes only on `POST`/`PATCH`; `GET /logout` renders a confirmation page rather than logging out.
- `http.CrossOriginProtection` (HTTP `Origin`/`Sec-Fetch-Site` checks) plus `SameSite=Lax` cookies.
- Every query, update, toggle, delete and export filters by the authenticated `user_id`; cross-user IDs return `404`.
- Request bodies on `POST`/`PATCH` are capped at 1 MiB with `http.MaxBytesReader`.
- Headers: `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: same-origin`, a baseline CSP allowing only same-origin scripts, and HSTS on HTTPS.
- Markdown is rendered with goldmark + bluemonday's UGC policy, restricted to `http`, `https` and `mailto` links (no `data:` URIs), with `rel="noopener noreferrer" target="_blank"` on external links.
- Panics are logged server-side and answered with a generic error; stack traces never reach clients.

## Project layout

| Path | What it holds |
| :--- | :--- |
| `main.go` | Env/flags, invite bootstrap, `-backup`, graceful HTTP server |
| `app.go` | App wiring, routes, middleware, template rendering |
| `auth.go` | Sessions, login/register/logout, throttling, invite helpers |
| `models.go` | Schema queries, board buckets, stage completion rules, progress formula |
| `handlers_*.go` | HTML pages and JSON API handlers |
| `ics.go` | RFC 5545 calendar generation with `golang-ical` |
| `theme.go` | Trackpocket-style three-colour theme engine and CSS token derivation |
| `timetable.go` | Weekly grid layout, collision detection and lanes |
| `markdown.go` | Sanitized Markdown with hardened external links |
| `dates.go` | Timezone-aware "today" and date helpers (with embedded `tzdata`) |
| `migrations/` | Embedded SQL schema (users, tasks, recurring quests, timetable, sessions) |
| `templates/`, `static/` | Server-rendered pages and progressive enhancement JS/CSS |
| `graphify-out/` | Knowledge graph of the codebase (`graph.html`, `graph.json`, `GRAPH_REPORT.md`) |

## Knowledge graph

`graphify-out/` contains a graphify knowledge graph of this repository: open `graphify-out/graph.html` in a browser, or read `graphify-out/GRAPH_REPORT.md` for communities, god nodes and suggested questions.

## Specification

The v1 technical specification lives in [`questlog_v1_specification.md`](questlog_v1_specification.md).

## License

MIT — see [LICENSE](LICENSE).
