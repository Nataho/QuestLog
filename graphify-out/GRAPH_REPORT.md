# Graph Report - QuestLog  (2026-12-27)

## Corpus Check
- Corpus is ~43,092 words - fits in a single context window. You may not need a graph.

## Summary
- 461 nodes · 1683 edges · 21 communities (16 shown, 5 thin omitted)
- Extraction: 62% EXTRACTED · 38% INFERRED · 0% AMBIGUOUS · INFERRED: 634 edges (avg confidence: 0.85)
- Token cost: 0 input · 0 output

## Community Hubs (Navigation)
- Tests & HTTP Contracts
- HTTP Handlers & Middleware
- Task Models & Board Rules
- ICS, Timetable & Dates
- QuestLog Docs & Templates
- Markdown & Login Throttle
- Database Pools & Migrations
- GitHub Actions CI
- Form Parsing & Config
- Campaign & Task Forms
- Auth Pages & Board View
- CLI Bootstrap & Invites
- Settings & JSON Export
- Guild Management UI
- Browser Interaction JS
- SQLite Session Store
- Layout & Design System
- Login & Register Templates
- QuestLog Package Root
- Logout Template

## God Nodes (most connected - your core abstractions)
1. `App` - 68 edges
2. `DB` - 46 edges
3. `utcStamp()` - 37 edges
4. `currentUser()` - 36 edges
5. `testEnv` - 27 edges
6. `TestSettingsProfilePasswordAdminAndExport()` - 23 edges
7. `newTestEnv()` - 23 edges
8. `TaskView` - 22 edges
9. `TestOwnershipIsolationAcrossPagesAndAPIs()` - 21 edges
10. `TestPageSmokeAllRoutesRenderCleanly()` - 20 edges

## Surprising Connections (you probably didn't know these)
- `taskcard Partial` --shares_data_with--> `TaskView`  [INFERRED]
  templates/partials.html → models.go
- `Google Calendar .ics Contract` --references--> `buildScheduleICS()`  [INFERRED]
  questlog_v1_specification.md → ics.go
- `Quest Board Page Template` --implements--> `Quest Board`  [INFERRED]
  templates/board.html → README.md
- `Error Page Template` --references--> `Quest Board`  [EXTRACTED]
  templates/error.html → README.md
- `Quest Editor Page Template` --implements--> `Objectives`  [INFERRED]
  templates/task_form.html → README.md

## Import Cycles
- None detected.

## Hyperedges (group relationships)
- **Quest Board UI Flow** — templates_board_quest_board_page, templates_partials_taskcard, templates_partials_timetable, templates_layout_layout, templates_layout_quick_log_quest_dialog, readme_quest_board, readme_board_bucketing [INFERRED 0.85]
- **Google Calendar .ics Export Flow** — readme_ics_exports, questlog_v1_specification_ics_contract, templates_board_quest_board_page, templates_schedule_timetable_page, templates_partials_timetable, ics_buildscheduleics [INFERRED 0.85]
- **Invite-Only Authentication Flow** — templates_login_login_page, templates_register_register_page, templates_logout_logout_page, templates_layout_layout, readme_security_model, questlog_v1_specification_security_rules [INFERRED 0.85]

## Communities (21 total, 5 thin omitted)

### Community 0 - "Tests & HTTP Contracts"
Cohesion: 0.11
Nodes (53): firstBlockID(), mustTaskView(), redirectID(), TestAPIContractsQuickAddRescheduleCompleteStages(), TestOwnershipIsolationAcrossPagesAndAPIs(), TestSecurityHeadersCSRFHealthAndBodyLimit(), cookieIsSessionValid(), TestLoginLogoutCookiesAndRateLimit() (+45 more)

### Community 1 - "HTTP Handlers & Middleware"
Cohesion: 0.13
Nodes (15): currentUser(), decodeJSON(), maxBody(), pathID(), writeJSON(), writeJSONError(), dayInfoAt(), isUniqueErr() (+7 more)

### Community 2 - "Task Models & Board Rules"
Cohesion: 0.09
Nodes (49): buildDeadlinesICS(), effectiveSubjectsForICS(), boardBuckets(), boolInt(), createBlock(), deleteBlock(), deleteInvite(), deleteProject() (+41 more)

### Community 3 - "ICS, Timetable & Dates"
Cohesion: 0.08
Nodes (38): addDays(), daysBetween(), dueLabel(), friendlyDay(), friendlyDayYear(), hmMinutes(), loadUserLocation(), normalizeDaysOfWeek() (+30 more)

### Community 4 - "QuestLog Docs & Templates"
Cohesion: 0.08
Nodes (34): Campaign Progress Formula, Core Business Rules, Homedroid Deployment & Backups, Google Calendar .ics Contract, Multi-Page Routes, Security & Multi-User Rules, SQLite Schema v1, Quest-Themed Terminology Map (+26 more)

### Community 5 - "Markdown & Login Throttle"
Cohesion: 0.09
Nodes (10): newApp(), newLoginLimiter(), pruneTimes(), TestLoginLimiterPerUserAndGlobal(), TestMarkdownSanitizationAndLinkHygiene(), hardenLinks(), newMarkdown(), Config (+2 more)

### Community 6 - "Database Pools & Migrations"
Cohesion: 0.19
Nodes (5): migrate(), nowStamp(), openDB(), TestDBPoolsWALForeignKeysAndBackup(), vacuumInto()

### Community 7 - "GitHub Actions CI"
Cohesion: 0.12
Nodes (15): runs-on, steps, jobs, check, name, on, pull_request, push (+7 more)

### Community 8 - "Form Parsing & Config"
Cohesion: 0.17
Nodes (8): formInt(), formInt64(), parseOptionalDate(), parseProjectForm(), parseTaskForm(), ctxKey, ErrorPage, TaskInput

### Community 9 - "Campaign & Task Forms"
Cohesion: 0.26
Nodes (10): projectFormFromView(), taskFormFromView(), Project, ProjectForm, ProjectPage, ProjectsPage, Subject, TaskForm (+2 more)

### Community 10 - "Auth Pages & Board View"
Cohesion: 0.19
Nodes (7): validEmail(), ptrBool(), Base, BoardPage, LoginPage, LogoutPage, RegisterPage

### Community 11 - "CLI Bootstrap & Invites"
Cohesion: 0.22
Nodes (9): generateInviteCode(), TestInviteCodeFormat(), createInviteCode(), envOr(), envTruthy(), main(), parseOptionalBool(), parseUint32Env() (+1 more)

### Community 12 - "Settings & JSON Export"
Cohesion: 0.36
Nodes (9): exportBackup, exportBlock, exportProject, exportStage, exportSubject, exportTask, exportUser, InviteForm (+1 more)

### Community 13 - "Guild Management UI"
Cohesion: 0.36
Nodes (8): hasEffectiveSubject(), validateSubjectForm(), validSwatch(), SubjectForm, SubjectPage, SubjectsPage, SubjectSummary, Swatch

### Community 14 - "Browser Interaction JS"
Cohesion: 0.36
Nodes (4): applyCompletionResult(), setCardPill(), updateBoardCounts(), updateEmptyState()

### Community 17 - "Layout & Design System"
Cohesion: 0.67
Nodes (3): Design System & Layout, Layout Template (layout), Quick Log Quest Dialog

## Knowledge Gaps
- **12 isolated node(s):** `questlog`, `Backups`, `Security & Multi-User Rules`, `Design System & Layout`, `Quick Log Quest Dialog` (+7 more)
  These have ≤1 connection - possible missing edges. (Counts symbols only; 63 node(s) total have ≤1 connection when file, concept and rationale nodes are included.)
- **5 thin communities (<3 nodes) omitted from report** — run `graphify query` to explore isolated nodes.

## Suggested Questions
_Questions this graph is uniquely positioned to answer:_

- **Why does `App` connect `HTTP Handlers & Middleware` to `Tests & HTTP Contracts`, `Task Models & Board Rules`, `Markdown & Login Throttle`, `Form Parsing & Config`, `SQLite Session Store`?**
  _High betweenness centrality (0.140) - this node is a cross-community bridge._
- **What connects `questlog`, `Backups`, `Security & Multi-User Rules` to the rest of the system?**
  _12 weakly-connected nodes found - possible missing edges._
- **Should `Tests & HTTP Contracts` be split into smaller, more focused modules?**
  _Cohesion score 0.10986804360298336 - nodes in this community are weakly interconnected._
- **Why does `Quest Board Page Template` connect `QuestLog Docs & Templates` to `HTTP Handlers & Middleware`?**
  _High betweenness centrality (0.060) - this node is a cross-community bridge._
- **Should `HTTP Handlers & Middleware` be split into smaller, more focused modules?**
  _Cohesion score 0.12753912753912755 - nodes in this community are weakly interconnected._
- **Why does `TaskView` connect `Task Models & Board Rules` to `Tests & HTTP Contracts`, `QuestLog Docs & Templates`, `Campaign & Task Forms`, `Auth Pages & Board View`, `Guild Management UI`?**
  _High betweenness centrality (0.055) - this node is a cross-community bridge._
- **Should `Task Models & Board Rules` be split into smaller, more focused modules?**
  _Cohesion score 0.08766233766233766 - nodes in this community are weakly interconnected._