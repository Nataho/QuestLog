package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func redirectID(t *testing.T, resp *http.Response) int64 {
	t.Helper()
	path := resp.Request.URL.Path
	idx := strings.LastIndex(path, "/")
	if idx < 0 {
		t.Fatalf("no id in path %q", path)
	}
	id, ok := formInt64(path[idx+1:])
	if !ok {
		t.Fatalf("bad id in path %q", path)
	}
	return id
}

func TestOwnershipIsolationAcrossPagesAndAPIs(t *testing.T) {
	e := newTestEnv(t)
	clientA := e.registerAndLogin("alpha", "Asia/Manila")
	clientB := e.registerAndLogin("beta", "Asia/Manila")
	userA := e.userByName("alpha")
	userB := e.userByName("beta")

	// User A creates a full set of records through the UI.
	resp, body := e.postForm(clientA, "/subjects", url.Values{"code": {"CS 101"}, "name": {"Data Structures"}, "color": {"#1F6FEB"}})
	mustStatus(t, resp, http.StatusOK, body)
	subjectA := redirectID(t, resp)

	resp, body = e.postForm(clientA, "/projects", url.Values{"title": {"Alpha Campaign"}, "subject_ids": {itoa(int(subjectA))}})
	mustStatus(t, resp, http.StatusOK, body)
	projectA := redirectID(t, resp)

	resp, body = e.postForm(clientA, "/tasks/new", url.Values{
		"title": {"Alpha Quest"}, "project_id": {itoa(int(projectA))}, "subject_ids": {itoa(int(subjectA))},
		"scheduled_date": {"2026-12-27"}, "description_md": {"secret alpha notes"},
	})
	mustStatus(t, resp, http.StatusOK, body)
	taskA := redirectID(t, resp)

	resp, body = e.postForm(clientA, "/tasks/"+itoa(int(taskA)), url.Values{"action": {"stage_add"}, "stage_title": {"Alpha Step"}})
	mustStatus(t, resp, http.StatusOK, body)
	stageA := e.addStageRaw(userA.ID, taskA, "Alpha Step 2", false, 0) // extra stage owned by A
	// Remove the extra raw stage so taskA has the one created via HTTP; keep one known stage.
	if _, err := deleteStage(e.db, userA.ID, stageA, utcStamp(e.clock)); err != nil {
		t.Fatalf("cleanup stage: %v", err)
	}
	resp, body = e.get(clientA, "/tasks/"+itoa(int(taskA)))
	mustStatus(t, resp, http.StatusOK, body)
	if len(mustTaskView(t, e, userA, taskA).Stages) != 1 {
		t.Fatalf("expected 1 stage on taskA")
	}
	stageA = mustTaskView(t, e, userA, taskA).Stages[0].ID

	resp, body = e.postForm(clientA, "/tasks/new", url.Values{"title": {"Alpha Zero Stage"}, "scheduled_date": {"2026-12-27"}})
	mustStatus(t, resp, http.StatusOK, body)
	taskAZero := redirectID(t, resp)

	resp, body = e.postForm(clientA, "/schedule", url.Values{
		"action": {"save"}, "title": {"Alpha Class"}, "subject_id": {itoa(int(subjectA))},
		"days": {"MO", "WE"}, "start_time": {"09:00"}, "end_time": {"10:00"},
		"term_start": {"2026-01-05"}, "term_end": {"2026-05-15"},
	})
	mustStatus(t, resp, http.StatusOK, body)
	blockA := firstBlockID(t, e, userA.ID)

	// User B cannot view or mutate A's pages.
	for _, path := range []string{
		"/projects/" + itoa(int(projectA)),
		"/tasks/" + itoa(int(taskA)),
		"/tasks/" + itoa(int(taskAZero)),
		"/subjects/" + itoa(int(subjectA)),
	} {
		resp, body = e.get(clientB, path)
		mustStatus(t, resp, http.StatusNotFound, body)
		mustNotContain(t, body, "Alpha Quest")
		mustNotContain(t, body, "Alpha Campaign")
		mustNotContain(t, body, "secret alpha notes")
	}
	// POST mutations and APIs return 404 for B.
	for _, tc := range []struct {
		path string
		vals url.Values
	}{
		{"/tasks/" + itoa(int(taskA)), url.Values{"action": {"save"}, "title": {"hijacked"}}},
		{"/tasks/" + itoa(int(taskA)), url.Values{"action": {"delete"}}},
		{"/tasks/" + itoa(int(taskA)), url.Values{"action": {"stage_add"}, "stage_title": {"evil"}}},
		{"/tasks/" + itoa(int(taskA)), url.Values{"action": {"stage_delete"}, "stage_id": {itoa(int(stageA))}}},
		{"/tasks/" + itoa(int(taskA)), url.Values{"action": {"stage_toggle"}, "stage_id": {itoa(int(stageA))}, "is_done": {"true"}}},
		{"/projects/" + itoa(int(projectA)), url.Values{"action": {"save"}, "title": {"hijacked"}}},
		{"/projects/" + itoa(int(projectA)), url.Values{"action": {"archive"}}},
		{"/projects/" + itoa(int(projectA)), url.Values{"action": {"delete"}}},
		{"/subjects/" + itoa(int(subjectA)), url.Values{"action": {"save"}, "code": {"X"}, "name": {"X"}, "color": {"#1F6FEB"}}},
		{"/subjects/" + itoa(int(subjectA)), url.Values{"action": {"archive"}}},
		{"/subjects/" + itoa(int(subjectA)), url.Values{"action": {"delete"}}},
		{"/schedule", url.Values{"action": {"delete"}, "id": {itoa(int(blockA))}}},
	} {
		resp, body = e.postForm(clientB, tc.path, tc.vals)
		mustStatus(t, resp, http.StatusNotFound, body)
	}
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPatch, "/api/stages/" + itoa(int(stageA)), map[string]any{"is_done": true}},
		{http.MethodPatch, "/api/tasks/" + itoa(int(taskA)) + "/complete", map[string]any{"completed": true}},
		{http.MethodPatch, "/api/tasks/" + itoa(int(taskAZero)) + "/complete", map[string]any{"completed": true}},
		{http.MethodPatch, "/api/tasks/" + itoa(int(taskA)) + "/reschedule", map[string]any{"scheduled_date": "2026-12-28"}},
	} {
		resp, body = e.postJSON(clientB, tc.method, tc.path, tc.body)
		mustStatus(t, resp, http.StatusNotFound, body)
		mustContain(t, body, `"error"`)
	}

	// A's data is intact after all hijack attempts.
	vA := mustTaskView(t, e, userA, taskA)
	if vA.Title != "Alpha Quest" || vA.CompletedAt != nil || len(vA.Stages) != 1 || vA.Stages[0].IsDone {
		t.Fatalf("taskA changed by user B: %+v", vA)
	}
	if _, err := getSubject(e.db, userA.ID, subjectA); err != nil {
		t.Fatalf("subjectA damaged: %v", err)
	}
	if p, err := getProject(e.db, userA.ID, projectA); err != nil || p.Title != "Alpha Campaign" || p.IsArchived {
		t.Fatalf("projectA damaged: %+v %v", p, err)
	}
	if blocks := mustBlocks(t, e, userA.ID); len(blocks) != 1 || blocks[0].Title != "Alpha Class" {
		t.Fatalf("blockA damaged: %+v", blocks)
	}

	// B's lists and exports never show A's records.
	for _, path := range []string{"/", "/projects", "/tasks", "/schedule", "/subjects", "/settings/export.json"} {
		resp, body = e.get(clientB, path)
		mustStatus(t, resp, http.StatusOK, body)
		for _, secret := range []string{"Alpha Campaign", "Alpha Quest", "Alpha Class", "Alpha Step", "secret alpha notes"} {
			mustNotContain(t, body, secret)
		}
	}
	_, schedB := e.get(clientB, "/export/schedule.ics")
	if strings.Contains(schedB, "Alpha Class") {
		t.Fatal("schedule export leaked A's block")
	}
	_, dlB := e.get(clientB, "/export/deadlines.ics")
	if strings.Contains(dlB, "Alpha") {
		t.Fatal("deadlines export leaked A's task")
	}

	// B cannot attach A's subject/project to B's own records.
	resp, body = e.postForm(clientB, "/tasks/new", url.Values{"title": {"B Quest"}, "project_id": {itoa(int(projectA))}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "does not exist")
	resp, body = e.postForm(clientB, "/tasks/new", url.Values{"title": {"B Quest"}, "subject_ids": {itoa(int(subjectA))}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	resp, body = e.postForm(clientB, "/projects", url.Values{"title": {"B Campaign"}, "subject_ids": {itoa(int(subjectA))}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	resp, body = e.postForm(clientB, "/schedule", url.Values{
		"action": {"save"}, "title": {"B Class"}, "subject_id": {itoa(int(subjectA))}, "days": {"MO"},
		"start_time": {"09:00"}, "end_time": {"10:00"}, "term_start": {"2026-01-05"}, "term_end": {"2026-05-15"},
	})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "Selected guild was not found")
	// B legitimately creates own task, then tries to attach A's ids on update.
	resp, body = e.postForm(clientB, "/tasks/new", url.Values{"title": {"B Own Quest"}})
	mustStatus(t, resp, http.StatusOK, body)
	taskB := redirectID(t, resp)
	resp, body = e.postForm(clientB, "/tasks/"+itoa(int(taskB)), url.Values{"action": {"save"}, "title": {"B Own Quest"}, "project_id": {itoa(int(projectA))}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	resp, body = e.postForm(clientB, "/tasks/"+itoa(int(taskB)), url.Values{"action": {"save"}, "title": {"B Own Quest"}, "subject_ids": {itoa(int(subjectA))}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	vB := mustTaskView(t, e, userB, taskB)
	if vB.ProjectID != nil || len(vB.Direct) != 0 || vB.Title != "B Own Quest" {
		t.Fatalf("taskB gained foreign relations: %+v", vB)
	}
}

func mustTaskView(t *testing.T, e *testEnv, u *User, id int64) *TaskView {
	t.Helper()
	v, err := getTaskView(e.db, u, id, e.clock)
	if err != nil {
		t.Fatalf("getTaskView(%d): %v", id, err)
	}
	return v
}

func firstBlockID(t *testing.T, e *testEnv, userID int64) int64 {
	t.Helper()
	blocks := mustBlocks(t, e, userID)
	if len(blocks) == 0 {
		t.Fatal("no blocks for user")
	}
	return blocks[0].ID
}

func TestSecurityHeadersCSRFHealthAndBodyLimit(t *testing.T) {
	e := newTestEnv(t)

	// Health check is public.
	resp, body := e.getAnon("/healthz")
	mustStatus(t, resp, http.StatusOK, body)
	if strings.TrimSpace(body) != "ok" {
		t.Fatalf("healthz body = %q", body)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
	if got := resp.Header.Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("X-Frame-Options = %q", got)
	}
	if got := resp.Header.Get("Referrer-Policy"); got != "same-origin" {
		t.Fatalf("Referrer-Policy = %q", got)
	}
	wantCSP := "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https:"
	if got := resp.Header.Get("Content-Security-Policy"); got != wantCSP {
		t.Fatalf("CSP = %q, want %q", got, wantCSP)
	}
	if got := resp.Header.Get("Strict-Transport-Security"); got != "" {
		t.Fatalf("HSTS should not be set over plain http, got %q", got)
	}

	// Unauthenticated page redirects to login; unauthenticated API returns 401 JSON.
	anon := e.newClient()
	resp, body = e.get(anon, "/")
	mustStatus(t, resp, http.StatusOK, body)
	if resp.Request.URL.Path != "/login" {
		t.Fatalf("anon / landed on %s", resp.Request.URL.Path)
	}
	resp, body = e.postJSON(anon, http.MethodPost, "/api/tasks/quick", map[string]any{"title": "nope"})
	mustStatus(t, resp, http.StatusUnauthorized, body)
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("API 401 content-type = %q", resp.Header.Get("Content-Type"))
	}
	mustContain(t, body, `"error"`)

	client := e.registerAndLogin("csrfuser", "Asia/Manila")

	// Cross-origin writes are blocked by CrossOriginProtection.
	crossHeaders := map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}
	resp, body = e.request(client, http.MethodPost, "/api/tasks/quick", strings.NewReader(`{"title":"evil"}`), "application/json", crossHeaders)
	mustStatus(t, resp, http.StatusForbidden, body)
	resp, body = e.request(client, http.MethodPost, "/tasks/new", strings.NewReader("title=evil"), "application/x-www-form-urlencoded", crossHeaders)
	mustStatus(t, resp, http.StatusForbidden, body)
	// Sec-Fetch-Site cross-site alone is enough to deny.
	resp, body = e.request(client, http.MethodPost, "/api/tasks/quick", strings.NewReader(`{"title":"evil2"}`), "application/json",
		map[string]string{"Sec-Fetch-Site": "cross-site"})
	mustStatus(t, resp, http.StatusForbidden, body)
	// Same-origin requests pass.
	sameHeaders := map[string]string{"Origin": e.srv.URL, "Sec-Fetch-Site": "same-origin"}
	resp, body = e.request(client, http.MethodPost, "/api/tasks/quick", strings.NewReader(`{"title":"same origin quest"}`), "application/json", sameHeaders)
	mustStatus(t, resp, http.StatusCreated, body)
	created := decodeBody[map[string]any](t, body)
	if created["scheduled_date"] != "2026-12-27" {
		t.Fatalf("quick add scheduled_date = %v", created["scheduled_date"])
	}
	// GET on state-changing endpoint is not allowed and creates nothing.
	resp, body = e.get(client, "/api/tasks/quick?title=notcreated")
	mustStatus(t, resp, http.StatusMethodNotAllowed, body)
	_ = body

	// Body limit: >1 MiB JSON returns an error and creates nothing.
	huge, _ := json.Marshal(map[string]any{"title": strings.Repeat("a", (2 << 20))})
	resp, body = e.request(client, http.MethodPost, "/api/tasks/quick", strings.NewReader(string(huge)), "application/json", nil)
	if resp.StatusCode != http.StatusBadRequest && resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize body status = %d body=%s", resp.StatusCode, truncate(body, 200))
	}

	// HTTPS behind Funnel/reverse proxy: HSTS and secure cookies come from the request,
	// while plain HTTP to the local host keeps working with the same config.
	httpsEnv := newTestEnvWithConfig(t, Config{PublicURL: "https://questlog.example.ts.net", ArgonMemoryKB: 8 * 1024, ArgonIters: 1})
	resp, body = httpsEnv.getAnon("/healthz")
	mustStatus(t, resp, http.StatusOK, body)
	if got := resp.Header.Get("Strict-Transport-Security"); got != "" {
		t.Fatalf("plain HTTP healthz should not send HSTS, got %q", got)
	}
	resp, body = httpsEnv.request(httpsEnv.newClient(), http.MethodGet, "/healthz", nil, "", map[string]string{"X-Forwarded-Proto": "https"})
	mustStatus(t, resp, http.StatusOK, body)
	if got := resp.Header.Get("Strict-Transport-Security"); got != "max-age=31536000; includeSubDomains" {
		t.Fatalf("forwarded HTTPS HSTS = %q", got)
	}
	// PublicURL is trusted for CSRF even though the local Host differs; the local
	// HTTP session cookie still round-trips because it is not marked Secure.
	httpsEnv.seedUser("trusted", "Asia/Manila", false)
	trustClient := httpsEnv.newClient()
	resp, body = httpsEnv.postForm(trustClient, "/login", url.Values{"username": {"trusted"}, "password": {"password123"}})
	mustStatus(t, resp, http.StatusOK, body)
	if resp.Request.URL.Path != "/" {
		t.Fatalf("local login with PublicURL configured landed on %s", resp.Request.URL.Path)
	}
	resp, body = httpsEnv.request(trustClient, http.MethodPost, "/api/tasks/quick", strings.NewReader(`{"title":"trusted origin"}`), "application/json",
		map[string]string{"Origin": "https://questlog.example.ts.net", "Sec-Fetch-Site": "same-site"})
	mustStatus(t, resp, http.StatusCreated, body)
}

func TestAPIContractsQuickAddRescheduleCompleteStages(t *testing.T) {
	e := newTestEnv(t)
	client := e.registerAndLogin("apiuser", "Asia/Manila")
	u := e.userByName("apiuser")

	// Quick add: defaults scheduled to today, validates input.
	resp, body := e.postJSON(client, http.MethodPost, "/api/tasks/quick", map[string]any{"title": "Quick review"})
	mustStatus(t, resp, http.StatusCreated, body)
	res := decodeBody[map[string]any](t, body)
	id := int64(res["id"].(float64))
	if res["title"] != "Quick review" || res["scheduled_date"] != "2026-12-27" || res["due_date"] != nil {
		t.Fatalf("quick add response = %+v", res)
	}
	resp, body = e.get(client, "/")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Quick review")
	// Board HTML shows it inside Active Quests, not Cleared.
	activeIdx := strings.Index(body, `id="active-list"`)
	clearedIdx := strings.Index(body, `id="cleared-list"`)
	quickIdx := strings.Index(body, "Quick review")
	if !(activeIdx < quickIdx && quickIdx < clearedIdx) {
		t.Fatalf("quick quest not in active list (active=%d quick=%d cleared=%d)", activeIdx, quickIdx, clearedIdx)
	}

	for _, payload := range []map[string]any{
		{"title": ""},
		{"title": strings.Repeat("x", 201)},
		{"title": "x", "due_date": "2026-13-40"},
		{"title": "x", "scheduled_date": "tomorrow"},
		{"title": "x", "project_id": -1},
	} {
		resp, body = e.postJSON(client, http.MethodPost, "/api/tasks/quick", payload)
		mustStatus(t, resp, http.StatusBadRequest, body)
	}
	// Cross-user project id rejected as bad input / not found.
	other := e.seedUser("otherapi", "Asia/Manila", false)
	pidOther, _ := createProject(e.db, other.ID, "Other Campaign", "", nil, 0, nil, utcStamp(e.clock))
	resp, body = e.postJSON(client, http.MethodPost, "/api/tasks/quick", map[string]any{"title": "steal", "project_id": pidOther})
	mustStatus(t, resp, http.StatusBadRequest, body)
	// With due date.
	resp, body = e.postJSON(client, http.MethodPost, "/api/tasks/quick", map[string]any{"title": "Quick due", "due_date": "2026-12-30"})
	mustStatus(t, resp, http.StatusCreated, body)
	resDue := decodeBody[map[string]any](t, body)
	if resDue["due_date"] != "2026-12-30" || resDue["scheduled_date"] != "2026-12-27" {
		t.Fatalf("quick add due response = %+v", resDue)
	}

	// 0-stage complete endpoint requires an explicit boolean.
	resp, body = e.postJSON(client, http.MethodPatch, "/api/tasks/"+itoa(int(id))+"/complete", map[string]any{})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "completed is required")
	resp, body = e.postJSON(client, http.MethodPatch, "/api/tasks/"+itoa(int(id))+"/complete", map[string]any{"completed": "yes"})
	mustStatus(t, resp, http.StatusBadRequest, body)
	resp, body = e.postJSON(client, http.MethodPatch, "/api/tasks/"+itoa(int(id))+"/complete", map[string]any{"completed": true})
	mustStatus(t, resp, http.StatusOK, body)
	comp := decodeBody[TaskCompletion](t, body)
	if !comp.Completed || comp.CompletedAt == nil || comp.TaskID != id {
		t.Fatalf("complete response = %+v", comp)
	}
	firstAt := *comp.CompletedAt
	e.clock = e.clock.Add(5 * time.Minute)
	resp, body = e.postJSON(client, http.MethodPatch, "/api/tasks/"+itoa(int(id))+"/complete", map[string]any{"completed": true})
	mustStatus(t, resp, http.StatusOK, body)
	comp2 := decodeBody[TaskCompletion](t, body)
	if comp2.CompletedAt == nil || *comp2.CompletedAt != firstAt {
		t.Fatalf("idempotent complete changed timestamp: %+v vs %s", comp2, firstAt)
	}
	// Board now shows it under Cleared Today.
	resp, body = e.get(client, "/")
	mustStatus(t, resp, http.StatusOK, body)
	clearedIdx = strings.Index(body, `id="cleared-list"`)
	quickIdx = strings.Index(body, "Quick review")
	if quickIdx < clearedIdx {
		t.Fatalf("completed quest should appear in cleared list (cleared=%d quick=%d)", clearedIdx, quickIdx)
	}
	resp, body = e.postJSON(client, http.MethodPatch, "/api/tasks/"+itoa(int(id))+"/complete", map[string]any{"completed": false})
	mustStatus(t, resp, http.StatusOK, body)
	comp3 := decodeBody[TaskCompletion](t, body)
	if comp3.Completed || comp3.CompletedAt != nil {
		t.Fatalf("uncomplete response = %+v", comp3)
	}

	// Reschedule endpoint: explicit date, default (empty object) to today, invalid date.
	resp, body = e.postJSON(client, http.MethodPatch, "/api/tasks/"+itoa(int(id))+"/reschedule", map[string]any{"scheduled_date": "2027-01-03"})
	mustStatus(t, resp, http.StatusOK, body)
	rs := decodeBody[map[string]any](t, body)
	if rs["scheduled_date"] != "2027-01-03" {
		t.Fatalf("reschedule response = %+v", rs)
	}
	if v := mustTaskView(t, e, u, id); strVal(v.ScheduledDate) != "2027-01-03" {
		t.Fatalf("scheduled_date not persisted: %v", strVal(v.ScheduledDate))
	}
	resp, body = e.postJSON(client, http.MethodPatch, "/api/tasks/"+itoa(int(id))+"/reschedule", map[string]any{"scheduled_date": "not-a-date"})
	mustStatus(t, resp, http.StatusBadRequest, body)
	resp, body = e.postJSON(client, http.MethodPatch, "/api/tasks/"+itoa(int(id))+"/reschedule", map[string]any{})
	mustStatus(t, resp, http.StatusOK, body)
	rs = decodeBody[map[string]any](t, body)
	if rs["scheduled_date"] != "2026-12-27" {
		t.Fatalf("default reschedule should use today, got %+v", rs)
	}

	// Stage endpoint with explicit is_done and 409 on the 0-stage endpoint for staged quests.
	resp, body = e.postForm(client, "/tasks/new", url.Values{"title": {"Staged API quest"}, "scheduled_date": {"2026-12-27"}})
	mustStatus(t, resp, http.StatusOK, body)
	stagedID := redirectID(t, resp)
	_, _, err := addStage(e.db, u.ID, stagedID, "Step 1", utcStamp(e.clock))
	if err != nil {
		t.Fatalf("addStage: %v", err)
	}
	_, _, _ = addStage(e.db, u.ID, stagedID, "Step 2", utcStamp(e.clock))
	staged := mustTaskView(t, e, u, stagedID)
	sA, sB := staged.Stages[0].ID, staged.Stages[1].ID

	resp, body = e.postJSON(client, http.MethodPatch, "/api/stages/"+itoa(int(sA)), map[string]any{})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "is_done is required")
	resp, body = e.postJSON(client, http.MethodPatch, "/api/stages/"+itoa(int(sA)), map[string]any{"is_done": true})
	mustStatus(t, resp, http.StatusOK, body)
	sc := decodeBody[TaskCompletion](t, body)
	if sc.TaskID != stagedID || sc.DoneCount != 1 || sc.TotalCount != 2 || sc.Completed || sc.CompletedAt != nil {
		t.Fatalf("stage patch result = %+v", sc)
	}
	// Explicit complete on staged quest is refused.
	resp, body = e.postJSON(client, http.MethodPatch, "/api/tasks/"+itoa(int(stagedID))+"/complete", map[string]any{"completed": true})
	mustStatus(t, resp, http.StatusConflict, body)
	mustContain(t, body, "objectives")
	resp, body = e.postJSON(client, http.MethodPatch, "/api/stages/"+itoa(int(sB)), map[string]any{"is_done": true})
	mustStatus(t, resp, http.StatusOK, body)
	sc = decodeBody[TaskCompletion](t, body)
	if !sc.Completed || sc.CompletedAt == nil || sc.DoneCount != 2 || sc.TotalCount != 2 {
		t.Fatalf("final stage result = %+v", sc)
	}
	resp, body = e.get(client, "/")
	mustStatus(t, resp, http.StatusOK, body)
	activeIdx = strings.Index(body, `id="active-list"`)
	clearedIdx = strings.Index(body, `id="cleared-list"`)
	stagedIdx := strings.Index(body, "Staged API quest")
	if !(clearedIdx < stagedIdx) || stagedIdx > strings.Index(body, `id="active-list"`) && stagedIdx < clearedIdx {
		t.Fatalf("staged quest should be under cleared (staged=%d active=%d cleared=%d)", stagedIdx, activeIdx, clearedIdx)
	}
	// Unchecking one objective reopens it.
	resp, body = e.postJSON(client, http.MethodPatch, "/api/stages/"+itoa(int(sA)), map[string]any{"is_done": false})
	mustStatus(t, resp, http.StatusOK, body)
	sc = decodeBody[TaskCompletion](t, body)
	if sc.Completed || sc.CompletedAt != nil || sc.DoneCount != 1 || sc.TotalCount != 2 {
		t.Fatalf("reopen result = %+v", sc)
	}
	mustContain(t, body, `"completed_at":null`)
}
