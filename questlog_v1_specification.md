# QuestLog v1 — Technical Specification

## 1. Purpose & Stack
Multi-user self-hosted student planner running as a single Go binary on Homedroid (Alpine ARM64) behind Tailscale Funnel (HTTPS).

- **Go:** 1.25+ stdlib `net/http.ServeMux` (method + `{id}` patterns), `html/template`, `embed` (templates, static assets, SQL migrations), `import _ "time/tzdata"`
- **SQLite:** `modernc.org/sqlite` (pure Go, `CGO_ENABLED=0`). Pin `modernc.org/libc` to match `modernc.org/sqlite`'s `go.mod`.
  - DSN: `file:<DB_PATH>?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)`
  - Two pools: `writeDB` (`SetMaxOpenConns(1)`, `SetConnMaxLifetime(0)`) and `readDB` (read-only pool, e.g. 4 conns, `SetConnMaxLifetime(0)`). Always use `BEGIN IMMEDIATE` or run writes exclusively through `writeDB` to avoid `SQLITE_BUSY` upgrade failures.
- **Libraries:**
  - Password hashing: `github.com/alexedwards/argon2id` (or `golang.org/x/crypto/bcrypt` if phone RAM/CPU makes Argon2id too slow — make memory cost configurable)
  - Sessions: `github.com/alexedwards/scs/v2` backed by a SQLite `sessions` table (`HttpOnly`, `Secure` when `BASE_URL` is `https://`, `SameSite=Lax`)
  - Markdown: `github.com/yuin/goldmark` (`>= v1.7.17`, mitigates CVE-2026-5160) with linkify enabled + `github.com/microcosm-cc/bluemonday` (`UGCPolicy()`, allow only `http`/`https`/`mailto` URLs, **do NOT allow `data:` URIs**, add `rel="noopener noreferrer"` and `target="_blank"` on external links)
  - `.ics`: `github.com/arran4/golang-ical` serialized with `cal.Serialize(ics.WithNewLineWindows)` for strict RFC 5545 CRLF (`\r\n`) endings
- **Env Vars:** `PORT` (default `8080`), `DB_PATH` (default `./data/questlog.db`), `BASE_URL`, `SECURE_COOKIES` (`true`/`false`), `CREATE_INVITE` / CLI flag `-create-invite` for bootstrap.

## 2. Quest-Themed Terminology Map
Keep SQL tables, Go structs, and URL routes clean and standard for maintainability; apply the Quest theme **only in user-facing UI labels, headings, empty states, and buttons**.

| Technical Concept | UI Label (Quest Theme) |
| :--- | :--- |
| Home `/` | **Quest Board** |
| `projects` | **Campaigns** |
| `tasks` | **Quests** |
| `task_stages` | **Objectives** (or **Steps**) |
| `subjects` | **Guilds** (or **Disciplines**) |
| `schedule_blocks` / `/schedule` | **Timetable** (or **Training Schedule**) |
| Overdue strip | **Overdue Quests** (Action: *Reclaim for Today*) |
| Tasks Today | **Active Quests** |
| Finished Today | **Cleared Today** |
| Upcoming tasks | **Upcoming Quests** |
| Quick-add button | **+ Log Quest** |
| Complete button (0-stage) | **Clear Quest** |
| `/settings` | **Outpost Settings** (or **Adventurer Profile**) |
| `invite_codes` | **Guild Invites** |
| `/export/schedule.ics` | **Export Schedule (`.ics`)** |
| `/export/deadlines.ics` | **Export Deadlines (`.ics`)** |

*Rule of thumb:* Keep labels crisp and immediately understandable to any student. Never sacrifice clarity for roleplay jargon (e.g., use "Due in 2d" and "Progress: 2/4 Objectives", not cryptic RPG slang).

## 3. Security & Multi-User Rules
- **Invite-only registration:** `/register` requires a valid, unexpired, under-limit code from `invite_codes` (*Guild Invite*). No open public signup.
- **CSRF:** Wrap state-changing routes with Go 1.25 `http.CrossOriginProtection` + `SameSite=Lax` cookies + HSTS header on HTTPS. Never mutate state on `GET`, `HEAD`, `OPTIONS`, or `TRACE`.
- **Ownership scoping:** Every read, update, delete, toggle, and export SQL query MUST filter by `user_id = ?` from the authenticated session (verify joined parent rows belong to the same `user_id`). Return `404` on cross-user IDs.
- **Rate limiting:** Per-username + conservative global login throttle, `http.MaxBytesReader` on POST/PATCH bodies, generic error messages on login failures, never expose stack traces.
- **Headers:** `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: same-origin`, baseline CSP (`default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https:`).

## 4. SQLite Schema (v1)
All timestamps stored in UTC ISO-8601 (`YYYY-MM-DDTHH:MM:SSZ`). All date-only columns stored as `YYYY-MM-DD` in the user's local IANA timezone.

```sql
CREATE TABLE users (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT NOT NULL UNIQUE COLLATE NOCASE,
  email TEXT UNIQUE COLLATE NOCASE,
  password_hash TEXT NOT NULL,
  timezone TEXT NOT NULL DEFAULT 'Asia/Manila',
  is_admin INTEGER NOT NULL DEFAULT 0,
  default_term_start TEXT, -- YYYY-MM-DD (used by schedule defaults)
  default_term_end TEXT,   -- YYYY-MM-DD
  created_at TEXT NOT NULL
);

CREATE TABLE invite_codes (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  code TEXT NOT NULL UNIQUE,
  created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
  max_uses INTEGER NOT NULL DEFAULT 1,
  used_count INTEGER NOT NULL DEFAULT 0,
  expires_at TEXT, -- nullable UTC ISO-8601
  created_at TEXT NOT NULL
);

CREATE TABLE sessions (
  token TEXT PRIMARY KEY,
  data BLOB NOT NULL,
  expiry REAL NOT NULL
);
CREATE INDEX sessions_expiry_idx ON sessions(expiry);

CREATE TABLE subjects (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  code TEXT NOT NULL,       -- e.g. CS 101
  name TEXT NOT NULL,       -- e.g. Data Structures
  color TEXT NOT NULL,      -- hex from curated contrast-safe swatches
  is_archived INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  UNIQUE(user_id, code)
);

CREATE TABLE projects (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  title TEXT NOT NULL,
  description_md TEXT NOT NULL DEFAULT '',
  due_date TEXT,            -- nullable YYYY-MM-DD
  is_archived INTEGER NOT NULL DEFAULT 0,
  sort_order INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE project_subjects (
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  subject_id INTEGER NOT NULL REFERENCES subjects(id) ON DELETE CASCADE,
  PRIMARY KEY (project_id, subject_id)
);

CREATE TABLE tasks (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  project_id INTEGER REFERENCES projects(id) ON DELETE SET NULL,
  title TEXT NOT NULL,
  description_md TEXT NOT NULL DEFAULT '',
  scheduled_date TEXT,      -- YYYY-MM-DD: when the student plans to tackle the quest
  due_date TEXT,            -- YYYY-MM-DD: hard deadline
  completed_at TEXT,        -- UTC ISO-8601; NULL = active/incomplete
  sort_order INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX tasks_user_dates_idx ON tasks(user_id, completed_at, scheduled_date, due_date);
CREATE INDEX tasks_project_idx ON tasks(project_id);

CREATE TABLE task_subjects (
  task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  subject_id INTEGER NOT NULL REFERENCES subjects(id) ON DELETE CASCADE,
  PRIMARY KEY (task_id, subject_id)
);

CREATE TABLE task_stages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  title TEXT NOT NULL,
  is_done INTEGER NOT NULL DEFAULT 0,
  sort_order INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX task_stages_task_idx ON task_stages(task_id, sort_order);

CREATE TABLE schedule_blocks (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  subject_id INTEGER REFERENCES subjects(id) ON DELETE SET NULL,
  title TEXT NOT NULL,
  days_of_week TEXT NOT NULL, -- comma-separated RFC 5545 tokens: MO,WE,FR
  start_time TEXT NOT NULL,   -- HH:MM (24h local user tz)
  end_time TEXT NOT NULL,     -- HH:MM (must be > start_time)
  location TEXT NOT NULL DEFAULT '',
  notes TEXT NOT NULL DEFAULT '',
  term_start TEXT NOT NULL,   -- YYYY-MM-DD
  term_end TEXT NOT NULL,     -- YYYY-MM-DD
  sequence INTEGER NOT NULL DEFAULT 0, -- increment on edit
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX schedule_blocks_user_idx ON schedule_blocks(user_id);
```

## 5. Core Business Rules
- **User "today":** Convert `time.Now().UTC()` into `time.LoadLocation(user.Timezone)` (fallback UTC if invalid). Compute `today` (`YYYY-MM-DD`) and UTC bounds `[startOfTodayUTC, endOfTodayUTC)` for filtering `completed_at`.
- **Subject (Guild) inheritance:** A Quest's **effective subjects** = union of `task_subjects` and its parent Campaign's `project_subjects` (computed on read). In UI, inherited pills render subtly (e.g. muted outline or link icon) and cannot be detached from the Quest without editing the parent Campaign.
- **Quest Board `/` buckets (no duplicates across buckets):**
  - **Overdue Quests strip** (shown only when non-empty): incomplete quests where `due_date < today` OR (`scheduled_date < today` AND `scheduled_date != ''`). Label clearly ("Due Xd ago" vs "Missed MMM D") with a one-click **Reclaim for Today** action (updates `scheduled_date = today`).
  - **Active Quests** (Tasks Today): incomplete quests where `scheduled_date == today` OR (`scheduled_date IS NULL` AND `due_date == today`). Ordered by `due_date IS NULL`, `due_date ASC`, `sort_order ASC`, `id ASC`.
  - **Cleared Today** (Finished Today): quests where `completed_at` falls within `[startOfTodayUTC, endOfTodayUTC)`. Ordered by `completed_at DESC`.
  - **Upcoming Quests:** incomplete quests where `scheduled_date > today` OR (`scheduled_date IS NULL` AND `due_date > today`), capped to next 14 days (max 15 items on `/`, link to `/tasks`).
  - **Campaigns strip:** non-archived projects ordered by `sort_order ASC, due_date ASC`, capped to 4 cards on `/` with a "View all" link to `/projects`.
- **Multi-objective completion & idempotency:**
  - `0` objectives: render plain checkbox; `PATCH /api/tasks/{id}/complete` accepts explicit `{"completed": true|false}`.
  - `1+` objectives: render segmented/linear progress bar (`done / total`). `PATCH /api/stages/{id}` accepts explicit `{"is_done": true|false}` (never blind toggle), runs in a single write transaction, recalculates counts, sets `tasks.completed_at = now_utc` when `done == total`, or clears `completed_at = NULL` when `done < total`. Return `{task_id, done_count, total_count, completed, completed_at}` so JS updates the DOM and moves the card between **Active Quests** and **Cleared Today**.
  - Deleting the last remaining unchecked objective re-evaluates and auto-clears the quest.
- **Campaign progress formula:** Average completion across its quests (each quest with objectives contributes `done/total`; each quest with 0 objectives contributes `1` if cleared else `0`), displayed alongside `X/Y quests cleared`.
- **Schedule collisions:** `/schedule` flags overlapping class blocks on the same day with a warning banner and renders overlapping blocks side-by-side inside the grid column.

## 6. Multi-Page Routes
| Route | Method | Purpose |
| :--- | :--- | :--- |
| `/login`, `/register`, `/logout` | GET/POST | Auth + Guild Invite code check |
| `/` | GET | **Quest Board**: `# Date Today` -> `Campaigns` (max 4) -> `Active Quests` \| `Cleared Today` (+ collapsible Overdue Quests strip above) -> `Timetable` (+ Export `.ics`) -> `Upcoming Quests` |
| `/projects`, `/projects/{id}` | GET/POST | **Campaigns** directory, create/archive, detail brief + grouped quests |
| `/tasks` | GET | **Quest Log** filterable browser (guild/subject, campaign, status, overdue, search) |
| `/tasks/new`, `/tasks/{id}` | GET/POST | Full quest editor/detail (Markdown description, dates, campaign, subject multi-select, objective CRUD) |
| `/schedule` | GET/POST | **Timetable** formatter (recurring class CRUD, default term dates, overlap check, Export `.ics`) |
| `/subjects`, `/subjects/{id}` | GET/POST | **Guilds** (Subject tags) CRUD with curated color swatches, archive, per-subject overview |
| `/settings` | GET/POST | **Outpost Settings**: timezone, default term start/end, password change, JSON backup download (and admin Guild Invite manager) |
| `/export/schedule.ics` | GET | User's recurring classes `.ics` (`Content-Type: text/calendar; charset=utf-8`) |
| `/export/deadlines.ics` | GET | User's incomplete quests with `due_date` as all-day `.ics` |
| `/api/stages/{id}` | PATCH | Explicit `{is_done}` update -> returns updated progress + completion state |
| `/api/tasks/{id}/complete` | PATCH | Explicit `{completed}` toggle for 0-objective quests |
| `/api/tasks/{id}/reschedule` | PATCH | Reclaim overdue/upcoming quest to `scheduled_date` (e.g. today) |
| `/api/tasks/quick` | POST | Lightweight **+ Log Quest** quick-add from `/` header |
| `/healthz` | GET | Unauthenticated liveness check (`SELECT 1` + `200 OK`) |

## 7. Google Calendar `.ics` Contract
- **No `VALARM`, no `COLOR`, no `CATEGORIES`**, strict RFC 5545 CRLF (`\r\n`).
- **`/export/schedule.ics`:**
  - `X-WR-CALNAME:QuestLog Classes`, `NAME:QuestLog Classes`, `X-WR-TIMEZONE:<user_tz>`
  - `UID:block-<id>-u<user_id>@questlog`
  - Snap `DTSTART` **forward** to the first actual date `>= term_start` whose weekday is in `days_of_week` (never blindly set `DTSTART = term_start`).
  - `DTSTART;TZID=<user_tz>:YYYYMMDDTHHMMSS`, `DTEND;TZID=<user_tz>:YYYYMMDDTHHMMSS`
  - `RRULE:FREQ=WEEKLY;BYDAY=...;UNTIL=<term_end 23:59:59 in user_tz converted to UTC Z>`
  - `SUMMARY:[CODE] Title` (omit `[CODE] ` if no subject), `SEQUENCE:<sequence>`, `DTSTAMP:<updated_at UTC Z>`, `LOCATION`, `DESCRIPTION`
- **`/export/deadlines.ics`:**
  - `X-WR-CALNAME:QuestLog Deadlines`, `NAME:QuestLog Deadlines`
  - Only incomplete quests where `due_date IS NOT NULL`.
  - `UID:task-<id>-u<user_id>@questlog`
  - All-day event: `DTSTART;VALUE=DATE:YYYYMMDD`, `DTEND;VALUE=DATE:<due_date + 1 day>`
  - `SUMMARY:[CODE] Title` (first subject code if multiple), `DESCRIPTION` lists all subject codes, campaign title, and objective count (`Progress: X/Y objectives`).
- **UI warning:** Display a short note next to both export buttons recommending desktop Google Calendar (`Settings -> Import & export`) into dedicated secondary calendars (`QuestLog Classes` / `QuestLog Deadlines`) so dropped classes can be cleanly wiped and re-imported.

## 8. Design System & Layout (60 / 30 / 10)
- Persistent compact top nav bar (`Quest Board`, `Campaigns`, `Quests`, `Timetable`, `Guilds`, `Settings`, `+ Log Quest`).
- Mobile fallback (`<= 768px`): stack `Cleared Today` (collapsed by default) below `Active Quests`; replace the 7-column weekly grid with a day-selector strip + agenda list of classes for the selected day.
- Curated subject swatches (8-10 presets) rendered as a small colored dot or 3-4px left stripe—never full neon pills that compete with `#1F6FEB`.
- CSS custom properties:
  - `--bg-primary: #1F242B` (60% canvas)
  - `--surface-light: #EEF3F9` (30% high-focus cards: Campaigns strip, Active Quests, Timetable sheet; primary ink on dark)
  - `--accent: #1F6FEB` (10% CTAs, progress bar fills, active nav/day, focus rings)
  - `--accent-hover: #388BFD`, `--accent-ink: #FFFFFF`
  - `--bg-elevated: #272D36`, `--border-dark: #37404C`, `--text-muted-dark: #9AA6B4`, `--link-on-dark: #58A6FF`, `--pill-bg-dark: #1F324E`
  - `--border-light: #D3DCE8`, `--text-muted-light: #4F5B6B`, `--link-on-light: #1959BD`, `--pill-bg-light: #D5E3F7`
  - `--progress-track-light: #D3DCE8`, `--progress-track-dark: #1F242B`
  - `--done-dark: #3FB950`, `--done-light: #1A7F37`, `--warn-dark: #E3B341`, `--danger-dark: #F87171`

## 9. Homedroid Deployment & Backups
- `.gitignore`: `*.db`, `*.db-wal`, `*.db-shm`, `.env`, `backups/`
- `.homedroid/pipeline.json`: run `go test ./...` before startup (failing step stops deploy and keeps the previous version running).
- Embedded migrations auto-run at startup before serving HTTP (tracked in `schema_migrations`).
- GitHub push webhook (`POST /hooks/github/<app>` with `Content-Type: application/json`, webhook secret `X-Hub-Signature-256`, `push` events only).
- Outpost Settings provides a one-click JSON export per user; admin script/cron snapshots SQLite with `VACUUM INTO 'backup-<date>.db'` (never plain `cp` in WAL mode).