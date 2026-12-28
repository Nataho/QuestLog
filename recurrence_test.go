package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func manilaNoon(day string) time.Time {
	t, _ := time.Parse("2006-01-02 15:04", day+" 12:00")
	return t.Add(-8 * time.Hour).UTC()
}

func allDays() string { return strings.Join(weekdayTokens, ",") }

func templateOccurrences(t *testing.T, e *testEnv, u *User, templateID int64) []*TaskView {
	t.Helper()
	views, err := queryTasks(e.db, u, e.clock, `t.recurrence_template_id = ?`, []any{templateID},
		`t.scheduled_date ASC, t.id ASC`, 0)
	if err != nil {
		t.Fatalf("occurrence query: %v", err)
	}
	return views
}

func TestRecurringOccurrencesGenerationAndIdempotency(t *testing.T) {
	e := newTestEnv(t)
	e.clock = manilaNoon("2026-12-27") // Sunday
	u := e.seedUser("recuruser", "Asia/Manila", false)
	now := utcStamp(e.clock)
	subj, _ := createSubject(e.db, u.ID, "HAB 101", "Habits", "#10b981", now)
	pid, _ := createProject(e.db, u.ID, "Routine", "", nil, 0, []int64{subj}, now)
	today := "2026-12-27"
	tplID, err := createTask(e.db, u.ID, TaskInput{
		Title: "Daily review", DescriptionMD: "Review notes", ProjectID: &pid,
		ScheduledDate: &today, Recurrence: "daily", RecurrenceDays: allDays(), SubjectIDs: []int64{subj},
	}, now)
	if err != nil {
		t.Fatalf("create template: %v", err)
	}
	_, _, _ = addStage(e.db, u.ID, tplID, "Read", now)
	_, _, _ = addStage(e.db, u.ID, tplID, "Summarize", now)

	// First run creates today's occurrence with copied subjects, project and fresh stages.
	if err := ensureRecurringOccurrences(e.db, u, e.clock); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	occs := templateOccurrences(t, e, u, tplID)
	if len(occs) != 1 {
		t.Fatalf("occurrences = %d, want 1", len(occs))
	}
	occ := occs[0]
	if strVal(occ.ScheduledDate) != today || strVal(occ.DueDate) != today {
		t.Fatalf("occurrence dates = %v / %v", strVal(occ.ScheduledDate), strVal(occ.DueDate))
	}
	if occ.Title != "Daily review" || occ.ProjectID == nil || *occ.ProjectID != pid {
		t.Fatalf("occurrence copy wrong: %+v", occ.Task)
	}
	if len(occ.Direct) != 1 || occ.Direct[0].ID != subj {
		t.Fatalf("occurrence subjects = %+v", occ.Direct)
	}
	if len(occ.Stages) != 2 || occ.Stages[0].IsDone || occ.Stages[1].IsDone || occ.Done != 0 {
		t.Fatalf("occurrence stages should be fresh and unchecked: %+v", occ.Stages)
	}
	if occ.IsTemplate || occ.RecurrenceTemplateID == nil || *occ.RecurrenceTemplateID != tplID {
		t.Fatalf("occurrence linkage wrong: %+v", occ.Task)
	}
	if occ.RepeatLabel != "Every day" {
		t.Fatalf("repeat label = %q", occ.RepeatLabel)
	}

	// Idempotent: a second run on the same day creates nothing.
	if err := ensureRecurringOccurrences(e.db, u, e.clock); err != nil {
		t.Fatalf("ensure second: %v", err)
	}
	if got := len(templateOccurrences(t, e, u, tplID)); got != 1 {
		t.Fatalf("idempotency failed: %d occurrences", got)
	}

	// Templates are hidden from the board and task lists; occurrences show up.
	_, active, _, _, _, err := boardBuckets(e.db, u, e.clock)
	if err != nil {
		t.Fatalf("boardBuckets: %v", err)
	}
	if len(active) != 1 || active[0].ID != occ.ID {
		t.Fatalf("active = %v, want only occurrence %d", taskIDs(active), occ.ID)
	}
	tplView, err := getTaskView(e.db, u, tplID, e.clock)
	if err != nil {
		t.Fatalf("getTaskView template: %v", err)
	}
	if !tplView.IsTemplate || tplView.RepeatLabel != "Every day" || tplView.Recurrence != "daily" {
		t.Fatalf("template view = %+v", tplView.Task)
	}
	listed, _ := listRecurringTemplates(e.db, u, e.clock, nil)
	if len(listed) != 1 || listed[0].ID != tplID {
		t.Fatalf("listRecurringTemplates = %v", taskIDs(listed))
	}
	allDefault, _ := queryTasks(e.db, u, e.clock, ``, nil, `t.id ASC`, 0)
	if len(allDefault) != 1 || allDefault[0].ID != occ.ID {
		t.Fatalf("default task query should include only occurrences: %v", taskIDs(allDefault))
	}

	// Complete Sunday's occurrence through its objectives.
	for i, st := range occ.Stages {
		res, err := setStageDone(e.db, u.ID, st.ID, true, now)
		if err != nil {
			t.Fatalf("complete occurrence stage: %+v %v", res, err)
		}
		if wantDone := i == len(occ.Stages)-1; res.Completed != wantDone {
			t.Fatalf("stage %d completion = %v, want %v", i, res.Completed, wantDone)
		}
	}
	// Next day: a fresh Monday occurrence appears; Sunday's completed copy stays as history.
	e.clock = manilaNoon("2026-12-28")
	if err := ensureRecurringOccurrences(e.db, u, e.clock); err != nil {
		t.Fatalf("ensure Monday: %v", err)
	}
	occs = templateOccurrences(t, e, u, tplID)
	if len(occs) != 2 {
		t.Fatalf("occurrences after Monday = %d, want 2", len(occs))
	}
	sun, mon := occs[0], occs[1]
	if strVal(sun.ScheduledDate) != "2026-12-27" || sun.CompletedAt == nil {
		t.Fatalf("Sunday history changed: %+v", sun.Task)
	}
	if strVal(mon.ScheduledDate) != "2026-12-28" || mon.CompletedAt != nil || mon.Done != 0 || len(mon.Stages) != 2 || mon.Stages[0].IsDone {
		t.Fatalf("Monday occurrence not fresh: %+v stages=%+v", mon.Task, mon.Stages)
	}
	_, active, cleared, _, _, _ := boardBuckets(e.db, u, e.clock)
	if len(active) != 1 || active[0].ID != mon.ID {
		t.Fatalf("Monday active = %v, want %d", taskIDs(active), mon.ID)
	}
	if len(cleared) != 0 {
		t.Fatalf("Sunday completion must not count as cleared today: %v", taskIDs(cleared))
	}
}

func TestRecurringWeekdaysStartEndAndDefaults(t *testing.T) {
	t.Run("weekly MO,WE on Sunday creates nothing until Monday", func(t *testing.T) {
		e := newTestEnv(t)
		e.clock = manilaNoon("2026-12-27") // Sunday
		u := e.seedUser("weekuser", "Asia/Manila", false)
		now := utcStamp(e.clock)
		start := "2026-12-27"
		tplID, _ := createTask(e.db, u.ID, TaskInput{Title: "Weekly", ScheduledDate: &start, Recurrence: "weekly", RecurrenceDays: "MO,WE"}, now)
		if err := ensureRecurringOccurrences(e.db, u, e.clock); err != nil {
			t.Fatal(err)
		}
		if got := len(templateOccurrences(t, e, u, tplID)); got != 0 {
			t.Fatalf("Sunday occurrences = %d, want 0", got)
		}
		e.clock = manilaNoon("2026-12-28") // Monday
		_ = ensureRecurringOccurrences(e.db, u, e.clock)
		if got := len(templateOccurrences(t, e, u, tplID)); got != 1 {
			t.Fatalf("Monday occurrences = %d, want 1", got)
		}
		e.clock = manilaNoon("2026-12-29") // Tuesday
		_ = ensureRecurringOccurrences(e.db, u, e.clock)
		if got := len(templateOccurrences(t, e, u, tplID)); got != 1 {
			t.Fatalf("Tuesday occurrences = %d, want 1 (no new)", got)
		}
		e.clock = manilaNoon("2026-12-30") // Wednesday
		_ = ensureRecurringOccurrences(e.db, u, e.clock)
		occs := templateOccurrences(t, e, u, tplID)
		if len(occs) != 2 || strVal(occs[0].ScheduledDate) != "2026-12-28" || strVal(occs[1].ScheduledDate) != "2026-12-30" {
			t.Fatalf("MO,WE occurrences = %v", taskIDs(occs))
		}
		if occs[0].RepeatLabel != "Weekly · Mon, Wed" {
			t.Fatalf("label = %q", occs[0].RepeatLabel)
		}
	})

	t.Run("daily custom days skips unchecked days", func(t *testing.T) {
		e := newTestEnv(t)
		e.clock = manilaNoon("2026-12-27") // Sunday
		u := e.seedUser("dailyuser", "Asia/Manila", false)
		now := utcStamp(e.clock)
		start := "2026-12-27"
		tplID, _ := createTask(e.db, u.ID, TaskInput{Title: "Weekdays", ScheduledDate: &start, Recurrence: "daily", RecurrenceDays: "MO,TU,WE,TH,FR"}, now)
		_ = ensureRecurringOccurrences(e.db, u, e.clock)
		if got := len(templateOccurrences(t, e, u, tplID)); got != 0 {
			t.Fatalf("Sunday weekday-only occurrences = %d", got)
		}
		e.clock = manilaNoon("2026-12-28") // Monday
		_ = ensureRecurringOccurrences(e.db, u, e.clock)
		occs := templateOccurrences(t, e, u, tplID)
		if len(occs) != 1 || occs[0].RepeatLabel != "Daily · Mon, Tue, Wed, Thu, Fri" {
			t.Fatalf("Monday weekday-only occurrences = %d labels=%v", len(occs), func() string {
				if len(occs) > 0 {
					return occs[0].RepeatLabel
				}
				return ""
			}())
		}
	})

	t.Run("start and end bounds", func(t *testing.T) {
		e := newTestEnv(t)
		e.clock = manilaNoon("2026-12-27")
		u := e.seedUser("bounduser", "Asia/Manila", false)
		now := utcStamp(e.clock)
		start := "2026-12-29"
		end := "2026-12-30"
		tplID, _ := createTask(e.db, u.ID, TaskInput{Title: "Bounded", ScheduledDate: &start, Recurrence: "daily", RecurrenceDays: allDays(), RecurrenceEnd: &end}, now)
		_ = ensureRecurringOccurrences(e.db, u, e.clock)
		if got := len(templateOccurrences(t, e, u, tplID)); got != 0 {
			t.Fatalf("before start occurrences = %d", got)
		}
		for _, day := range []string{"2026-12-29", "2026-12-30", "2026-12-31"} {
			e.clock = manilaNoon(day)
			_ = ensureRecurringOccurrences(e.db, u, e.clock)
		}
		occs := templateOccurrences(t, e, u, tplID)
		if len(occs) != 2 || strVal(occs[0].ScheduledDate) != "2026-12-29" || strVal(occs[1].ScheduledDate) != "2026-12-30" {
			t.Fatalf("bounded occurrences = %v", taskIDs(occs))
		}
	})

	t.Run("empty daily days defaults to every day; timezone respected", func(t *testing.T) {
		e := newTestEnv(t)
		e.clock = manilaNoon("2026-12-27")
		u := e.seedUser("tzuser", "America/New_York", false) // 2026-12-26 23:00 in New York
		now := utcStamp(e.clock)
		start := "2026-12-26"
		tplID, _ := createTask(e.db, u.ID, TaskInput{Title: "TZ daily", ScheduledDate: &start, Recurrence: "daily"}, now)
		_ = ensureRecurringOccurrences(e.db, u, e.clock)
		occs := templateOccurrences(t, e, u, tplID)
		if len(occs) != 1 || strVal(occs[0].ScheduledDate) != "2026-12-26" {
			t.Fatalf("timezone occurrence = %+v", occs)
		}
	})
}

func TestRecurringTemplateGuardsEditingAndDeletion(t *testing.T) {
	e := newTestEnv(t)
	e.clock = manilaNoon("2026-12-27") // Sunday
	u := e.seedUser("edituser", "Asia/Manila", false)
	other := e.seedUser("otherrecur", "Asia/Manila", false)
	now := utcStamp(e.clock)
	start := "2026-12-27"
	tplID, _ := createTask(e.db, u.ID, TaskInput{Title: "Stretch", ScheduledDate: &start, Recurrence: "daily", RecurrenceDays: allDays()}, now)
	stageTpl, _, _ := addStage(e.db, u.ID, tplID, "Neck", now)
	_, _, _ = addStage(e.db, u.ID, tplID, "Back", now)
	if err := ensureRecurringOccurrences(e.db, u, e.clock); err != nil {
		t.Fatal(err)
	}
	occ := templateOccurrences(t, e, u, tplID)[0]

	// Templates cannot be completed directly (API/model guard).
	if _, err := setTaskCompleted(e.db, u.ID, tplID, true, now); err != ErrTemplate {
		t.Fatalf("setTaskCompleted on template err = %v, want ErrTemplate", err)
	}
	if _, err := setStageDone(e.db, u.ID, stageTpl, true, now); err != ErrTemplate {
		t.Fatalf("setStageDone on template err = %v, want ErrTemplate", err)
	}

	// Occurrence stages are independent from the template's stages.
	if res, err := setStageDone(e.db, u.ID, occ.Stages[0].ID, true, now); err != nil || res.Completed || res.DoneCount != 1 {
		t.Fatalf("occurrence stage toggle = %+v %v", res, err)
	}

	// Adding an objective to the template refreshes today's incomplete occurrence,
	// keeping the occurrence's already-checked first objective? No: regeneration
	// replaces incomplete occurrences, so the occurrence restarts fresh.
	if _, _, err := addStage(e.db, u.ID, tplID, "Shoulders", now); err != nil {
		t.Fatal(err)
	}
	if err := refreshRecurringOccurrences(e.db, u, tplID, e.clock); err != nil {
		t.Fatal(err)
	}
	occs := templateOccurrences(t, e, u, tplID)
	if len(occs) != 1 {
		t.Fatalf("occurrences after refresh = %d", len(occs))
	}
	occ = occs[0]
	if len(occ.Stages) != 3 || occ.Done != 0 {
		t.Fatalf("refreshed occurrence stages = %+v", occ.Stages)
	}

	// Editing the template title updates today's incomplete occurrence.
	newTitle := "Stretch v2"
	if err := updateTask(e.db, u.ID, tplID, TaskInput{Title: newTitle, ScheduledDate: &start, Recurrence: "daily", RecurrenceDays: allDays()}, now); err != nil {
		t.Fatal(err)
	}
	if err := refreshRecurringOccurrences(e.db, u, tplID, e.clock); err != nil {
		t.Fatal(err)
	}
	occs = templateOccurrences(t, e, u, tplID)
	if len(occs) != 1 || occs[0].Title != newTitle {
		t.Fatalf("template title edit not reflected: %+v", occs)
	}

	// Completed occurrences survive template edits and series changes.
	for _, st := range occs[0].Stages {
		if _, err := setStageDone(e.db, u.ID, st.ID, true, now); err != nil {
			t.Fatalf("complete occurrence stage: %v", err)
		}
	}
	if err := updateTask(e.db, u.ID, tplID, TaskInput{Title: "Stretch v3", ScheduledDate: &start, Recurrence: "daily", RecurrenceDays: "MO"}, now); err != nil {
		t.Fatal(err)
	}
	if err := refreshRecurringOccurrences(e.db, u, tplID, e.clock); err != nil {
		t.Fatal(err)
	}
	occs = templateOccurrences(t, e, u, tplID)
	if len(occs) != 1 || occs[0].CompletedAt == nil {
		t.Fatalf("completed history lost on edit: %+v", occs)
	}

	// Convert template to a one-time quest: incomplete occurrences are removed
	// and it becomes visible as a regular task.
	tpl2, _ := createTask(e.db, u.ID, TaskInput{Title: "Temporary repeat", ScheduledDate: &start, Recurrence: "daily", RecurrenceDays: allDays()}, now)
	if err := refreshRecurringOccurrences(e.db, u, tpl2, e.clock); err != nil {
		t.Fatal(err)
	}
	if got := len(templateOccurrences(t, e, u, tpl2)); got != 1 {
		t.Fatalf("temp occurrences = %d", got)
	}
	if err := updateTask(e.db, u.ID, tpl2, TaskInput{Title: "Now one-time", ScheduledDate: &start}, now); err != nil {
		t.Fatal(err)
	}
	if err := refreshRecurringOccurrences(e.db, u, tpl2, e.clock); err != nil {
		t.Fatal(err)
	}
	if got := len(templateOccurrences(t, e, u, tpl2)); got != 0 {
		t.Fatalf("incomplete occurrences after conversion = %d, want 0", got)
	}
	view, err := getTaskView(e.db, u, tpl2, e.clock)
	if err != nil || view.IsTemplate || view.Recurrence != "none" || view.RepeatLabel != "" {
		t.Fatalf("converted task = %+v %v", view, err)
	}

	// Deleting a template cascades its generated occurrences.
	tpl3, _ := createTask(e.db, u.ID, TaskInput{Title: "Delete series", ScheduledDate: &start, Recurrence: "daily", RecurrenceDays: allDays()}, now)
	_ = refreshRecurringOccurrences(e.db, u, tpl3, e.clock)
	tpl3Occ := templateOccurrences(t, e, u, tpl3)
	if len(tpl3Occ) != 1 {
		t.Fatalf("tpl3 occurrences = %d", len(tpl3Occ))
	}
	if err := deleteTask(e.db, u.ID, tpl3); err != nil {
		t.Fatal(err)
	}
	if _, err := getTaskView(e.db, u, tpl3Occ[0].ID, e.clock); err != ErrNotFound {
		t.Fatalf("occurrence survived template delete: %v", err)
	}

	// Cross-user isolation: other users cannot see or generate this user's series.
	if got := len(templateOccurrences(t, e, other, tplID)); got != 0 {
		t.Fatalf("other user sees occurrences: %d", got)
	}
	if _, err := getTaskView(e.db, other, tplID, e.clock); err != ErrNotFound {
		t.Fatalf("cross-user template get err = %v", err)
	}
	if _, err := setStageDone(e.db, other.ID, occs[0].Stages[0].ID, true, now); err != ErrNotFound {
		t.Fatalf("cross-user stage on occurrence err = %v", err)
	}
}

func TestRecurringHTTPFlowAndDefaults(t *testing.T) {
	e := newTestEnv(t)
	e.clock = manilaNoon("2026-12-27") // Sunday in Manila
	client := e.registerAndLogin("httpuser", "Asia/Manila")
	u := e.userByName("httpuser")

	// Daily default: every day, starts today, no due date, idempotent occurrence today.
	resp, body := e.postForm(client, "/tasks/new", url.Values{
		"title": {"Daily review"}, "recurrence": {"daily"},
	})
	mustStatus(t, resp, http.StatusOK, body)
	tplID := redirectID(t, resp)
	if resp.Request.URL.Path != "/tasks/"+itoa(int(tplID)) {
		t.Fatalf("created recurring task landed on %s", resp.Request.URL.Path)
	}
	tpl := mustTaskView(t, e, u, tplID)
	if !tpl.IsTemplate || tpl.Recurrence != "daily" || tpl.RecurrenceDays != allDays() || strVal(tpl.ScheduledDate) != "2026-12-27" || tpl.DueDate != nil {
		t.Fatalf("daily template = %+v", tpl.Task)
	}
	if tpl.RepeatLabel != "Every day" {
		t.Fatalf("daily label = %q", tpl.RepeatLabel)
	}
	occs := templateOccurrences(t, e, u, tplID)
	if len(occs) != 1 || strVal(occs[0].ScheduledDate) != "2026-12-27" || occs[0].Title != "Daily review" {
		t.Fatalf("daily occurrence = %+v", occs)
	}
	occs[0] = mustTaskView(t, e, u, occs[0].ID)
	if !strings.Contains(body, "Repeating Quest") || !strings.Contains(body, "Every day") || !strings.Contains(body, `value="daily" selected`) {
		t.Fatalf("template page missing repeating affordances: %s", truncate(body, 400))
	}
	// Template page has no objective checkbox toggles for its own stages (none yet),
	// and offers Repeat controls.
	mustContain(t, body, "Repeat days")
	mustContain(t, body, `name="recurrence"`)

	// Board shows today's occurrence with the Every day pill, not the template.
	resp, body = e.get(client, "/")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Daily review")
	mustContain(t, body, "pill-repeat")
	mustContain(t, body, "Every day")
	activeIdx := strings.Index(body, `id="active-list"`)
	clearedIdx := strings.Index(body, `id="cleared-list"`)
	cardIdx := strings.Index(body, "Daily review")
	if !(activeIdx < cardIdx && cardIdx < clearedIdx) {
		t.Fatalf("occurrence not in Active Quests (active=%d card=%d cleared=%d)", activeIdx, cardIdx, clearedIdx)
	}

	// /tasks lists the repeating series separately.
	resp, body = e.get(client, "/tasks")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Repeating Quests")
	mustContain(t, body, "Edit series")
	mustContain(t, body, "↻ Every day")

	// Deadline export includes the occurrence once, never the hidden template.
	resp, body = e.get(client, "/export/deadlines.ics")
	mustStatus(t, resp, http.StatusOK, body)
	if got := strings.Count(body, "SUMMARY:Daily review"); got != 1 {
		t.Fatalf("deadlines ICS Daily review events = %d, want 1", got)
	}

	// Editing the template updates today's incomplete occurrence.
	resp, body = e.postForm(client, "/tasks/"+itoa(int(tplID)), url.Values{
		"action": {"save"}, "title": {"Daily review v2"}, "recurrence": {"daily"},
		"scheduled_date": {"2026-12-27"},
	})
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Daily review v2")
	occs = templateOccurrences(t, e, u, tplID)
	if len(occs) != 1 || occs[0].Title != "Daily review v2" {
		t.Fatalf("edited occurrence = %+v", occs)
	}

	// Adding an objective on the template copies it to today's occurrence.
	resp, body = e.postForm(client, "/tasks/"+itoa(int(tplID)), url.Values{"action": {"stage_add"}, "stage_title": {"Read one page"}})
	mustStatus(t, resp, http.StatusOK, body)
	tpl = mustTaskView(t, e, u, tplID)
	if len(tpl.Stages) != 1 {
		t.Fatalf("template stages = %d", len(tpl.Stages))
	}
	occs = templateOccurrences(t, e, u, tplID)
	if len(occs) != 1 || len(occs[0].Stages) != 1 || occs[0].Done != 0 {
		t.Fatalf("occurrence after stage add = %+v", occs)
	}
	// API on template is refused; API on the occurrence works and clears it.
	resp, body = e.postJSON(client, http.MethodPatch, "/api/stages/"+itoa(int(tpl.Stages[0].ID)), map[string]any{"is_done": true})
	mustStatus(t, resp, http.StatusConflict, body)
	mustContain(t, body, "daily occurrences")
	resp, body = e.postJSON(client, http.MethodPatch, "/api/tasks/"+itoa(int(tplID))+"/complete", map[string]any{"completed": true})
	mustStatus(t, resp, http.StatusConflict, body)
	resp, body = e.postForm(client, "/tasks/"+itoa(int(tplID)), url.Values{"action": {"complete"}, "completed": {"true"}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "repeating quest template")
	occNow := mustTaskView(t, e, u, occs[0].ID)
	resp, body = e.postJSON(client, http.MethodPatch, "/api/stages/"+itoa(int(occNow.Stages[0].ID)), map[string]any{"is_done": true})
	mustStatus(t, resp, http.StatusOK, body)
	sc := decodeBody[TaskCompletion](t, body)
	if !sc.Completed || sc.CompletedAt == nil {
		t.Fatalf("occurrence completion = %+v", sc)
	}
	// Editing an occurrence keeps its repeat badge/series linkage.
	resp, body = e.postForm(client, "/tasks/"+itoa(int(occNow.ID)), url.Values{
		"action": {"save"}, "title": {"Daily review (today only)"}, "sort_order": {"0"},
	})
	mustStatus(t, resp, http.StatusOK, body)
	edited := mustTaskView(t, e, u, occNow.ID)
	if edited.Title != "Daily review (today only)" || edited.RecurrenceTemplateID == nil || *edited.RecurrenceTemplateID != tplID || edited.Recurrence != "daily" {
		t.Fatalf("edited occurrence lost linkage: %+v", edited.Task)
	}
	// Template was not accidentally completed by any of the above.
	tpl = mustTaskView(t, e, u, tplID)
	if tpl.CompletedAt != nil {
		t.Fatalf("template completed_at set: %v", *tpl.CompletedAt)
	}

	// Weekly with no days defaults to the scheduled date's weekday (Wed 2026-12-30).
	resp, body = e.postForm(client, "/tasks/new", url.Values{
		"title": {"Weekly essay"}, "recurrence": {"weekly"}, "scheduled_date": {"2026-12-30"},
	})
	mustStatus(t, resp, http.StatusOK, body)
	weeklyID := redirectID(t, resp)
	weekly := mustTaskView(t, e, u, weeklyID)
	if weekly.Recurrence != "weekly" || weekly.RecurrenceDays != "WE" || strVal(weekly.ScheduledDate) != "2026-12-30" {
		t.Fatalf("weekly template = %+v", weekly.Task)
	}
	if weekly.RepeatLabel != "Weekly · Wed" {
		t.Fatalf("weekly label = %q", weekly.RepeatLabel)
	}
	if got := len(templateOccurrences(t, e, u, weeklyID)); got != 0 {
		t.Fatalf("weekly future-start occurrences today = %d, want 0", got)
	}
	// On Wednesday a login (or the background ticker) creates the occurrence.
	e.clock = manilaNoon("2026-12-30")
	loginClient := e.newClient()
	resp, body = e.postForm(loginClient, "/login", url.Values{"username": {"httpuser"}, "password": {"password123"}})
	mustStatus(t, resp, http.StatusOK, body)
	if got := len(templateOccurrences(t, e, u, weeklyID)); got != 1 {
		t.Fatalf("weekly occurrence on Wednesday = %d, want 1", got)
	}
	// Weekly with no dates at all defaults to today's weekday (Wednesday now).
	resp, body = e.postForm(client, "/tasks/new", url.Values{"title": {"Midweek"}, "recurrence": {"weekly"}})
	mustStatus(t, resp, http.StatusOK, body)
	midID := redirectID(t, resp)
	mid := mustTaskView(t, e, u, midID)
	if mid.RecurrenceDays != "WE" || strVal(mid.ScheduledDate) != "2026-12-30" {
		t.Fatalf("weekly default without dates = %+v", mid.Task)
	}
	if got := len(templateOccurrences(t, e, u, midID)); got != 1 {
		t.Fatalf("weekly today's occurrence = %d, want 1", got)
	}

	// Daily with custom days (weekdays only) stores those days and skips unmatched days.
	resp, body = e.postForm(client, "/tasks/new", url.Values{
		"title": {"Weekday habit"}, "recurrence": {"daily"}, "repeat_days": {"MO", "TU", "WE", "TH", "FR"},
	})
	mustStatus(t, resp, http.StatusOK, body)
	habitID := redirectID(t, resp)
	habit := mustTaskView(t, e, u, habitID)
	if habit.RecurrenceDays != "MO,TU,WE,TH,FR" || habit.RepeatLabel != "Daily · Mon, Tue, Wed, Thu, Fri" {
		t.Fatalf("custom daily = %+v label=%q", habit.Task, habit.RepeatLabel)
	}
	// Wednesday is a weekday so today's occurrence exists.
	if got := len(templateOccurrences(t, e, u, habitID)); got != 1 {
		t.Fatalf("weekday habit Wednesday occurrence = %d, want 1", got)
	}

	// Validation errors.
	for _, tc := range []struct {
		vals url.Values
		want string
	}{
		{url.Values{"title": {"X"}, "recurrence": {"hourly"}}, "Unknown repeat option."},
		{url.Values{"title": {"X"}, "recurrence": {"weekly"}, "scheduled_date": {"2026-12-30"}, "repeat_until": {"2026-12-29"}}, "on or after the start date"},
		{url.Values{"title": {"X"}, "recurrence": {"daily"}, "repeat_until": {"2026-02-30"}}, "Repeat until must be"},
		{url.Values{"title": {"X"}, "recurrence": {"daily"}, "repeat_days": {"XX"}}, "Repeat days are invalid."},
	} {
		resp, body = e.postForm(client, "/tasks/new", tc.vals)
		mustStatus(t, resp, http.StatusBadRequest, body)
		mustContain(t, body, tc.want)
	}

	// Converting the daily template back to a one-time quest removes its incomplete occurrence.
	resp, body = e.postForm(client, "/tasks/"+itoa(int(tplID)), url.Values{
		"action": {"save"}, "title": {"One-time now"}, "recurrence": {"none"}, "scheduled_date": {"2026-12-30"},
	})
	mustStatus(t, resp, http.StatusOK, body)
	tpl = mustTaskView(t, e, u, tplID)
	if tpl.IsTemplate || tpl.Recurrence != "none" {
		t.Fatalf("template not converted: %+v", tpl.Task)
	}

	// export.json includes repeating templates.
	resp, body = e.get(client, "/settings/export.json")
	mustStatus(t, resp, http.StatusOK, body)
	backup := decodeBody[exportBackup](t, body)
	foundTemplate := false
	for _, tk := range backup.Tasks {
		if tk.ID == weeklyID && tk.Recurrence == "weekly" && tk.RecurrenceDays == "WE" {
			foundTemplate = true
		}
	}
	if !foundTemplate {
		t.Fatalf("export missing weekly template")
	}
}
