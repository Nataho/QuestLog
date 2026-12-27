package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTasksFilterBrowser(t *testing.T) {
	e := newTestEnv(t)
	client := e.registerAndLogin("browser", "Asia/Manila")
	u := e.userByName("browser")
	now := utcStamp(e.clock)

	s1, _ := createSubject(e.db, u.ID, "CS 101", "Data Structures", "#1F6FEB", now)
	s2, _ := createSubject(e.db, u.ID, "MATH 101", "Calculus", "#2DA44E", now)
	pid, _ := createProject(e.db, u.ID, "Thesis", "", nil, 0, []int64{s2}, now)
	today := "2026-12-27"
	dueLater := "2026-12-30"
	duePast := "2026-12-25"
	t1, _ := createTask(e.db, u.ID, TaskInput{Title: "Alpha notes", DescriptionMD: "lecture notes for chapter 1", ScheduledDate: &today, SubjectIDs: []int64{s1}}, now)
	t2, _ := createTask(e.db, u.ID, TaskInput{Title: "Beta thesis", ProjectID: &pid, DueDate: &dueLater}, now)
	t3, _ := createTask(e.db, u.ID, TaskInput{Title: "Gamma overdue", DueDate: &duePast, SubjectIDs: []int64{s1}}, now)
	t4, _ := createTask(e.db, u.ID, TaskInput{Title: "Delta finished", ScheduledDate: &today, SubjectIDs: []int64{s2}}, now)
	if _, err := setTaskCompleted(e.db, u.ID, t4, true, now); err != nil {
		t.Fatalf("complete: %v", err)
	}

	resp, body := e.get(client, "/tasks")
	mustStatus(t, resp, http.StatusOK, body)
	for _, title := range []string{"Alpha notes", "Beta thesis", "Gamma overdue", "Delta finished"} {
		mustContain(t, body, title)
	}
	mustNotContain(t, body, "ZgotmplZ")

	// Search matches title or description.
	resp, body = e.get(client, "/tasks?q=Alpha")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Alpha notes")
	mustNotContain(t, body, "Beta thesis")
	resp, body = e.get(client, "/tasks?q=lecture")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Alpha notes")
	mustNotContain(t, body, "Gamma overdue")

	// Status filters.
	resp, body = e.get(client, "/tasks?status=completed")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Delta finished")
	mustNotContain(t, body, "Alpha notes")
	resp, body = e.get(client, "/tasks?status=active")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Alpha notes")
	mustContain(t, body, "Beta thesis")
	mustNotContain(t, body, "Delta finished")

	// Overdue only.
	resp, body = e.get(client, "/tasks?overdue=1")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Gamma overdue")
	mustNotContain(t, body, "Alpha notes")
	mustNotContain(t, body, "Beta thesis")
	mustNotContain(t, body, "Delta finished")

	// Guild filter includes inherited subjects from the campaign.
	resp, body = e.get(client, "/tasks?subject="+itoa(int(s2)))
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Beta thesis")
	mustContain(t, body, "Delta finished")
	mustNotContain(t, body, "Alpha notes")

	// Campaign filters, including "no campaign".
	resp, body = e.get(client, "/tasks?project="+itoa(int(pid)))
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Beta thesis")
	mustNotContain(t, body, "Alpha notes")
	resp, body = e.get(client, "/tasks?project=none")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Alpha notes")
	mustContain(t, body, "Gamma overdue")
	mustNotContain(t, body, "Beta thesis")

	// Combined query keeps only matching results and shows Reset.
	resp, body = e.get(client, "/tasks?status=active&overdue=1&q=Gamma")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Gamma overdue")
	mustNotContain(t, body, "Alpha notes")
	mustContain(t, body, "Reset")

	// Empty result state.
	resp, body = e.get(client, "/tasks?q=nomatchxyz")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "No quests match these filters.")

	// Cross-user subject filter returns nothing from this user's data.
	clientB := e.registerAndLogin("browser2", "Asia/Manila")
	resp, body = e.get(clientB, "/tasks?subject="+itoa(int(s1)))
	mustStatus(t, resp, http.StatusOK, body)
	mustNotContain(t, body, "Alpha notes")
	mustNotContain(t, body, "Gamma overdue")

	_ = t1
	_ = t2
	_ = t3
}

func TestPageSmokeAllRoutesRenderCleanly(t *testing.T) {
	e := newTestEnv(t)
	client := e.registerAndLogin("smoketester", "Asia/Manila")
	u := e.userByName("smoketester")
	now := utcStamp(e.clock)

	s1, _ := createSubject(e.db, u.ID, "CS 101", "Data Structures", "#1F6FEB", now)
	pid, _ := createProject(e.db, u.ID, "Smoke Campaign", "Brief **markdown**", nil, 0, []int64{s1}, now)
	today := "2026-12-27"
	due := "2026-12-30"
	tid, _ := createTask(e.db, u.ID, TaskInput{Title: "Smoke Quest", DescriptionMD: "Hello *world*", ProjectID: &pid, ScheduledDate: &today, DueDate: &due}, now)
	e.addStageRaw(u.ID, tid, "Stage 1", true, 0)
	e.addStageRaw(u.ID, tid, "Stage 2", false, 1)
	t2, _ := createTask(e.db, u.ID, TaskInput{Title: "Overdue Smoke", DueDate: ptrStr("2026-12-20")}, now)
	_ = t2
	_, _ = createBlock(e.db, u.ID, BlockInput{SubjectID: &s1, Title: "Smoke Lecture", DaysOfWeek: "MO,WE", StartTime: "09:00", EndTime: "10:30", TermStart: "2026-01-05", TermEnd: "2026-05-15", Location: "Room 1"}, now)

	paths := []string{
		"/", "/projects", "/projects/" + itoa(int(pid)), "/tasks", "/tasks/new",
		"/tasks/new?project=" + itoa(int(pid)),
		"/tasks/" + itoa(int(tid)), "/schedule", "/schedule?edit=" + itoa(int(firstBlockID(t, e, u.ID))),
		"/subjects", "/subjects/" + itoa(int(s1)), "/settings", "/settings/export.json",
		"/export/schedule.ics", "/export/deadlines.ics", "/logout",
	}
	for _, path := range paths {
		resp, body := e.get(client, path)
		mustStatus(t, resp, http.StatusOK, body)
		mustNotContain(t, body, "ZgotmplZ")
		if strings.Contains(path, "tasks") || path == "/" {
			mustContain(t, body, "Smoke")
		}
	}
	// Board contains quest board sections and labels.
	_, body := e.get(client, "/")
	for _, label := range []string{"Overdue Quests", "Reclaim for Today", "Campaigns", "Active Quests", "Cleared Today", "Timetable", "Upcoming Quests"} {
		mustContain(t, body, label)
	}
	mustContain(t, body, "Export Schedule (.ics)")
	mustContain(t, body, "Export Deadlines (.ics)")
	mustContain(t, body, "QuestLog Deadlines")
	mustContain(t, body, "Settings → Import &amp; export")
	// Subject dot style and progress widths survive html/template escaping.
	mustContain(t, body, "--dot: #1F6FEB")
	mustContain(t, body, "1/2 Objectives")

	// Auth pages render for anonymous visitors.
	anon := e.newClient()
	for _, path := range []string{"/login", "/register", "/logout"} {
		resp, body := e.get(anon, path)
		mustStatus(t, resp, http.StatusOK, body)
		mustNotContain(t, body, "ZgotmplZ")
	}
	// Static assets are embedded and served.
	for _, asset := range []string{"/static/style.css", "/static/app.js"} {
		resp, body := e.getAnon(asset)
		mustStatus(t, resp, http.StatusOK, body)
		if len(body) < 500 {
			t.Fatalf("static asset %s too small (%d bytes)", asset, len(body))
		}
	}
}

func ptrStr(s string) *string { return &s }

func TestScheduleHTTPCRUDCollisionsAndValidation(t *testing.T) {
	e := newTestEnv(t)
	client := e.registerAndLogin("schedulist", "Asia/Manila")
	u := e.userByName("schedulist")
	sid, _ := createSubject(e.db, u.ID, "MATH 101", "Algebra", "#D29922", utcStamp(e.clock))

	// Initially empty timetable.
	resp, body := e.get(client, "/schedule")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "No classes yet.")
	mustNotContain(t, body, "Schedule collision")

	create := func(title, start, end string, days ...string) {
		t.Helper()
		vals := url.Values{
			"action": {"save"}, "title": {title}, "subject_id": {itoa(int(sid))},
			"start_time": {start}, "end_time": {end},
			"term_start": {"2026-01-05"}, "term_end": {"2026-05-15"},
			"location": {"Room 204"}, "notes": {"Bring notes"},
		}
		for _, d := range days {
			vals.Add("days", d)
		}
		resp, body := e.postForm(client, "/schedule", vals)
		mustStatus(t, resp, http.StatusOK, body)
		if resp.Request.URL.Path != "/schedule" {
			t.Fatalf("create block landed on %s", resp.Request.URL.Path)
		}
	}
	create("Algebra", "09:00", "10:30", "MO")
	create("Lab", "09:30", "11:00", "MO")
	create("History", "13:00", "14:00", "TU")

	blocks := mustBlocks(t, e, u.ID)
	if len(blocks) != 3 {
		t.Fatalf("blocks = %d, want 3", len(blocks))
	}
	resp, body = e.get(client, "/schedule")
	mustStatus(t, resp, http.StatusOK, body)
	mustNotContain(t, body, "ZgotmplZ")
	mustContain(t, body, "Schedule collision")
	mustContain(t, body, "overlaps")
	mustContain(t, body, "tt-overlap")
	// Side-by-side lane placement is rendered as inline percentages.
	mustContain(t, body, "left: 0.00%; width: 50.00%")
	mustContain(t, body, "left: 50.00%; width: 50.00%")
	mustContain(t, body, `style="--hours: 9"`)
	// Board shows the timetable too.
	resp, body = e.get(client, "/")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Algebra")
	mustContain(t, body, "Export Schedule (.ics)")

	// Edit link pre-fills the form and switches to editing mode.
	editID := blocks[0].ID
	resp, body = e.get(client, "/schedule?edit="+itoa(int(editID)))
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Edit Class Block")
	mustContain(t, body, `value="Algebra"`)
	mustContain(t, body, `name="id" value="`+itoa(int(editID))+`"`)
	mustContain(t, body, `name="days" value="MO" checked`)

	// Update increments sequence and refreshes updated_at.
	e.clock = e.clock.Add(30 * time.Minute)
	resp, body = e.postForm(client, "/schedule", url.Values{
		"action": {"save"}, "id": {itoa(int(editID))}, "title": {"Algebra II"}, "subject_id": {itoa(int(sid))},
		"days": {"MO", "WE"}, "start_time": {"08:00"}, "end_time": {"09:00"},
		"term_start": {"2026-01-05"}, "term_end": {"2026-05-15"},
	})
	mustStatus(t, resp, http.StatusOK, body)
	blocks = mustBlocks(t, e, u.ID)
	var updated ScheduleBlock
	for _, b := range blocks {
		if b.ID == editID {
			updated = b
		}
	}
	if updated.Title != "Algebra II" || updated.DaysOfWeek != "MO,WE" || updated.Sequence != 1 || updated.UpdatedAt != utcStamp(e.clock) {
		t.Fatalf("updated block = %+v", updated)
	}

	// Validation failures return 400 and create nothing.
	before := len(mustBlocks(t, e, u.ID))
	bad := []struct {
		name string
		vals url.Values
		want string
	}{
		{"no title", url.Values{"action": {"save"}, "days": {"MO"}, "start_time": {"09:00"}, "end_time": {"10:00"}, "term_start": {"2026-01-05"}, "term_end": {"2026-05-15"}}, "Class title is required."},
		{"no days", url.Values{"action": {"save"}, "title": {"X"}, "start_time": {"09:00"}, "end_time": {"10:00"}, "term_start": {"2026-01-05"}, "term_end": {"2026-05-15"}}, "Pick at least one day"},
		{"bad day token", url.Values{"action": {"save"}, "title": {"X"}, "days": {"XX"}, "start_time": {"09:00"}, "end_time": {"10:00"}, "term_start": {"2026-01-05"}, "term_end": {"2026-05-15"}}, "Pick at least one day"},
		{"time format", url.Values{"action": {"save"}, "title": {"X"}, "days": {"MO"}, "start_time": {"9:00"}, "end_time": {"10:00"}, "term_start": {"2026-01-05"}, "term_end": {"2026-05-15"}}, "HH:MM"},
		{"end before start", url.Values{"action": {"save"}, "title": {"X"}, "days": {"MO"}, "start_time": {"10:00"}, "end_time": {"10:00"}, "term_start": {"2026-01-05"}, "term_end": {"2026-05-15"}}, "End time must be after start time."},
		{"bad term date", url.Values{"action": {"save"}, "title": {"X"}, "days": {"MO"}, "start_time": {"09:00"}, "end_time": {"10:00"}, "term_start": {"2026-02-30"}, "term_end": {"2026-05-15"}}, "valid YYYY-MM-DD"},
		{"term order", url.Values{"action": {"save"}, "title": {"X"}, "days": {"MO"}, "start_time": {"09:00"}, "end_time": {"10:00"}, "term_start": {"2026-05-15"}, "term_end": {"2026-01-05"}}, "on or after term start"},
	}
	for _, tc := range bad {
		resp, body = e.postForm(client, "/schedule", tc.vals)
		mustStatus(t, resp, http.StatusBadRequest, body)
		mustContain(t, body, tc.want)
	}
	if after := len(mustBlocks(t, e, u.ID)); after != before {
		t.Fatalf("invalid schedule posts created blocks: %d -> %d", before, after)
	}

	// Updating someone else's/nonexistent block is 404.
	resp, body = e.postForm(client, "/schedule", url.Values{
		"action": {"save"}, "id": {"99999"}, "title": {"Ghost"}, "days": {"MO"}, "start_time": {"09:00"}, "end_time": {"10:00"},
		"term_start": {"2026-01-05"}, "term_end": {"2026-05-15"},
	})
	mustStatus(t, resp, http.StatusNotFound, body)

	// Another user's schedule page lists none of these blocks.
	clientB := e.registerAndLogin("schedulist2", "Asia/Manila")
	resp, body = e.get(clientB, "/schedule")
	mustStatus(t, resp, http.StatusOK, body)
	mustNotContain(t, body, "Algebra")
	mustNotContain(t, body, "History")
	resp, body = e.postForm(clientB, "/schedule", url.Values{"action": {"delete"}, "id": {itoa(int(editID))}})
	mustStatus(t, resp, http.StatusNotFound, body)

	// Delete works for the owner.
	resp, body = e.postForm(client, "/schedule", url.Values{"action": {"delete"}, "id": {itoa(int(editID))}})
	mustStatus(t, resp, http.StatusOK, body)
	if len(mustBlocks(t, e, u.ID)) != before-1 {
		t.Fatalf("block not deleted")
	}
	resp, body = e.postForm(client, "/schedule", url.Values{"action": {"delete"}, "id": {itoa(int(editID))}})
	mustStatus(t, resp, http.StatusNotFound, body)
}

func TestProjectTaskAndSubjectCRUFFlows(t *testing.T) {
	e := newTestEnv(t)
	client := e.registerAndLogin("crafter", "Asia/Manila")
	u := e.userByName("crafter")

	// Subject create + validation.
	resp, body := e.postForm(client, "/subjects", url.Values{"code": {"CS 101"}, "name": {"Data Structures"}, "color": {"#1F6FEB"}})
	mustStatus(t, resp, http.StatusOK, body)
	sid := redirectID(t, resp)
	resp, body = e.postForm(client, "/subjects", url.Values{"code": {"CS 101"}, "name": {"Duplicate"}, "color": {"#2DA44E"}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "already have a guild")
	resp, body = e.postForm(client, "/subjects", url.Values{"code": {"BAD"}, "name": {"Bad color"}, "color": {"#FF00FF"}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "colour swatches")
	resp, body = e.postForm(client, "/subjects/"+itoa(int(sid)), url.Values{"action": {"save"}, "code": {"CS 102"}, "name": {"Algorithms"}, "color": {"#2DA44E"}})
	mustStatus(t, resp, http.StatusOK, body)
	resp, body = e.get(client, "/subjects")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "CS 102")
	mustContain(t, body, "Algorithms")
	// Archive hides nothing from overview but marks archived.
	resp, body = e.postForm(client, "/subjects/"+itoa(int(sid)), url.Values{"action": {"archive"}})
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Archived")
	resp, body = e.postForm(client, "/subjects/"+itoa(int(sid)), url.Values{"action": {"unarchive"}})
	mustStatus(t, resp, http.StatusOK, body)
	mustNotContain(t, body, "Guild · Archived")

	// Project create with markdown/XSS and guilds.
	resp, body = e.postForm(client, "/projects", url.Values{
		"title": {"Capstone"}, "description_md": {"**Bold** [safe](https://example.com) [bad](javascript:alert(1)) <script>alert(1)</script>"},
		"due_date": {"2026-12-31"}, "sort_order": {"2"}, "subject_ids": {itoa(int(sid))},
	})
	mustStatus(t, resp, http.StatusOK, body)
	pid := redirectID(t, resp)
	mustContain(t, body, "<strong>Bold</strong>")
	mustContain(t, body, `rel="noopener noreferrer" target="_blank"`)
	mustNotContain(t, body, "<script>alert(1)</script>")
	mustNotContain(t, body, `href="javascript:alert(1)"`)
	mustContain(t, body, "&lt;script&gt;alert(1)&lt;/script&gt;") // raw markdown stays inert inside the textarea
	mustContain(t, body, "0%")
	mustContain(t, body, "0/0 quests cleared")
	mustContain(t, body, "CS 102")

	// Invalid project inputs.
	resp, body = e.postForm(client, "/projects", url.Values{"title": {"Bad due"}, "due_date": {"2026-02-30"}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	resp, body = e.postForm(client, "/projects", url.Values{"title": {""}})
	mustStatus(t, resp, http.StatusBadRequest, body)

	// New task form with ?project= preselects the campaign, and shows inherited guilds.
	resp, body = e.get(client, "/tasks/new?project="+itoa(int(pid)))
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, `<option value="`+itoa(int(pid))+`" selected>`)

	// Create task in campaign with a direct guild.
	resp, body = e.postForm(client, "/tasks/new", url.Values{
		"title": {"Write chapter"}, "description_md": {"Step *one* [x](https://example.com) <img src=x onerror=alert(1)>"},
		"project_id": {itoa(int(pid))}, "scheduled_date": {"2026-12-27"}, "due_date": {"2026-12-30"},
		"sort_order": {"3"}, "subject_ids": {itoa(int(sid))},
	})
	mustStatus(t, resp, http.StatusOK, body)
	tid := redirectID(t, resp)
	mustContain(t, body, "Write chapter")
	mustContain(t, body, "Step <em>one</em>")
	mustNotContain(t, body, "<img")
	mustNotContain(t, body, "<img src=x")
	mustContain(t, body, "No objectives")

	// Validation on create.
	resp, body = e.postForm(client, "/tasks/new", url.Values{"title": {""}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "Quest title is required.")
	resp, body = e.postForm(client, "/tasks/new", url.Values{"title": {"X"}, "scheduled_date": {"2026-13-01"}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "Scheduled date must be")

	// 0-stage Clear Quest / Reopen through the form.
	resp, body = e.postForm(client, "/tasks/"+itoa(int(tid)), url.Values{"action": {"complete"}, "completed": {"true"}})
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Reopen Quest")
	if v := mustTaskView(t, e, u, tid); v.CompletedAt == nil {
		t.Fatal("form complete did not clear the quest")
	}
	resp, body = e.postForm(client, "/tasks/"+itoa(int(tid)), url.Values{"action": {"complete"}, "completed": {"false"}})
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Clear Quest")

	// Objectives CRUD through forms.
	resp, body = e.postForm(client, "/tasks/"+itoa(int(tid)), url.Values{"action": {"stage_add"}, "stage_title": {""}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "Objective title is required.")
	resp, body = e.postForm(client, "/tasks/"+itoa(int(tid)), url.Values{"action": {"stage_add"}, "stage_title": {"Outline"}})
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Outline")
	mustContain(t, body, "0/1 Objectives")
	resp, body = e.postForm(client, "/tasks/"+itoa(int(tid)), url.Values{"action": {"stage_add"}, "stage_title": {"Draft"}})
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "0/2 Objectives")
	stages := mustTaskView(t, e, u, tid).Stages
	// Form toggle marks one done.
	resp, body = e.postForm(client, "/tasks/"+itoa(int(tid)), url.Values{"action": {"stage_toggle"}, "stage_id": {itoa(int(stages[0].ID))}, "is_done": {"true"}})
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "1/2 Objectives")
	// 0-stage complete action now refused for staged task.
	resp, body = e.postForm(client, "/tasks/"+itoa(int(tid)), url.Values{"action": {"complete"}, "completed": {"true"}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "has objectives")
	// Stage delete through form: delete the unchecked Draft -> auto-clears quest.
	resp, body = e.postForm(client, "/tasks/"+itoa(int(tid)), url.Values{"action": {"stage_delete"}, "stage_id": {itoa(int(stages[1].ID))}})
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "1/1 Objectives")
	if v := mustTaskView(t, e, u, tid); v.CompletedAt == nil {
		t.Fatal("deleting last unchecked objective should auto-clear")
	}
	mustContain(t, body, "pill-done")

	// Save task edits.
	resp, body = e.postForm(client, "/tasks/"+itoa(int(tid)), url.Values{
		"action": {"save"}, "title": {"Write chapter 2"}, "project_id": {""}, "scheduled_date": {"2027-01-04"},
		"due_date": {"2027-01-10"}, "sort_order": {"7"}, "description_md": {"Updated"},
	})
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Write chapter 2")
	mustContain(t, body, "Updated")
	v := mustTaskView(t, e, u, tid)
	if v.ProjectID != nil || strVal(v.ScheduledDate) != "2027-01-04" || strVal(v.DueDate) != "2027-01-10" || v.SortOrder != 7 || len(v.Direct) != 0 {
		t.Fatalf("task update didn't persist: %+v", v)
	}

	// Project progress reflects quests; archive/unarchive; edit subjects.
	resp, body = e.get(client, "/projects/"+itoa(int(pid)))
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "0/0 quests cleared")
	resp, body = e.postForm(client, "/projects/"+itoa(int(pid)), url.Values{"action": {"archive"}})
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Archived")
	resp, body = e.get(client, "/projects")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Archived Campaigns")
	resp, body = e.postForm(client, "/projects/"+itoa(int(pid)), url.Values{"action": {"unarchive"}})
	mustStatus(t, resp, http.StatusOK, body)
	resp, body = e.postForm(client, "/projects/"+itoa(int(pid)), url.Values{"action": {"save"}, "title": {"Capstone v2"}, "sort_order": {"1"}})
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Capstone v2")

	// Delete project: quest stays, campaign link gone.
	resp, body = e.postForm(client, "/projects/"+itoa(int(pid)), url.Values{"action": {"delete"}})
	mustStatus(t, resp, http.StatusOK, body)
	if resp.Request.URL.Path != "/projects" {
		t.Fatalf("delete project landed on %s", resp.Request.URL.Path)
	}
	resp, body = e.get(client, "/projects/"+itoa(int(pid)))
	mustStatus(t, resp, http.StatusNotFound, body)
	if got := mustTaskView(t, e, u, tid); got.Title != "Write chapter 2" {
		t.Fatalf("task lost on project delete: %+v", got)
	}

	// Delete task through the form.
	resp, body = e.postForm(client, "/tasks/"+itoa(int(tid)), url.Values{"action": {"delete"}})
	mustStatus(t, resp, http.StatusOK, body)
	if resp.Request.URL.Path != "/tasks" {
		t.Fatalf("delete task landed on %s", resp.Request.URL.Path)
	}
	resp, body = e.get(client, "/tasks/"+itoa(int(tid)))
	mustStatus(t, resp, http.StatusNotFound, body)

	// Subject overview and delete.
	resp, body = e.get(client, "/subjects/"+itoa(int(sid)))
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "CS 102")
	mustContain(t, body, "Algorithms")
	resp, body = e.postForm(client, "/subjects/"+itoa(int(sid)), url.Values{"action": {"delete"}})
	mustStatus(t, resp, http.StatusOK, body)
	if resp.Request.URL.Path != "/subjects" {
		t.Fatalf("delete subject landed on %s", resp.Request.URL.Path)
	}
	resp, body = e.get(client, "/subjects/"+itoa(int(sid)))
	mustStatus(t, resp, http.StatusNotFound, body)
}

func TestInheritedSubjectsCannotBeDetachedOnTaskEditor(t *testing.T) {
	e := newTestEnv(t)
	client := e.registerAndLogin("heir", "Asia/Manila")
	u := e.userByName("heir")
	now := utcStamp(e.clock)
	sCampaign, _ := createSubject(e.db, u.ID, "CS 101", "Data Structures", "#1F6FEB", now)
	sDirect, _ := createSubject(e.db, u.ID, "GE 101", "History", "#D29922", now)
	pid, _ := createProject(e.db, u.ID, "Thesis", "", nil, 0, []int64{sCampaign}, now)
	tid, _ := createTask(e.db, u.ID, TaskInput{Title: "Chapter", ProjectID: &pid, SubjectIDs: []int64{sDirect}}, now)

	resp, body := e.get(client, "/tasks/"+itoa(int(tid)))
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "pill-inherited")
	mustContain(t, body, "Inherited from campaign")
	// The campaign's subject is not a checked editable checkbox on the task form;
	// the direct guild is checked.
	mustNotContain(t, body, `value="`+itoa(int(sCampaign))+`" checked`)
	mustContain(t, body, `value="`+itoa(int(sDirect))+`" checked`)
	// Submitting the form with only the direct guild keeps inherited subjects from the campaign.
	resp, body = e.postForm(client, "/tasks/"+itoa(int(tid)), url.Values{"action": {"save"}, "title": {"Chapter"}, "project_id": {itoa(int(pid))}, "subject_ids": {itoa(int(sDirect))}})
	mustStatus(t, resp, http.StatusOK, body)
	v := mustTaskView(t, e, u, tid)
	if len(v.Direct) != 1 || v.Direct[0].ID != sDirect || len(v.Inherited) != 1 || v.Inherited[0].ID != sCampaign {
		t.Fatalf("subjects after save: direct=%+v inherited=%+v", v.Direct, v.Inherited)
	}
}
