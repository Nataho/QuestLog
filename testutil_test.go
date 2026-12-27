package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

type testEnv struct {
	t      *testing.T
	db     *DB
	app    *App
	srv    *httptest.Server
	clock  time.Time
	client *http.Client
}

var inviteCodeRe = regexp.MustCompile(`^[A-Z2-9]{4}-[A-Z2-9]{4}$`)

func newTestEnv(t *testing.T) *testEnv {
	return newTestEnvWithConfig(t, Config{ArgonMemoryKB: 8 * 1024, ArgonIters: 1})
}

func newTestEnvWithConfig(t *testing.T, cfg Config) *testEnv {
	t.Helper()
	db, err := openDB(filepath.Join(t.TempDir(), "questlog-test.db"))
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	env := &testEnv{
		t:     t,
		db:    db,
		clock: time.Date(2026, 12, 27, 4, 0, 0, 0, time.UTC), // 12:00 in Asia/Manila
	}
	if cfg.ArgonMemoryKB == 0 {
		cfg.ArgonMemoryKB = 8 * 1024
	}
	if cfg.ArgonIters == 0 {
		cfg.ArgonIters = 1
	}
	app, err := newApp(db, cfg)
	if err != nil {
		db.Close()
		t.Fatalf("newApp: %v", err)
	}
	app.now = func() time.Time { return env.clock }
	env.app = app
	env.srv = httptest.NewServer(app.Handler())
	env.client = env.newClient()
	t.Cleanup(func() {
		env.srv.Close()
		db.Close()
	})
	return env
}

func (e *testEnv) newClient() *http.Client {
	jar, err := cookiejar.New(nil)
	if err != nil {
		e.t.Fatalf("cookiejar: %v", err)
	}
	return &http.Client{Jar: jar}
}

func (e *testEnv) request(client *http.Client, method, path string, body io.Reader, contentType string, headers map[string]string) (*http.Response, string) {
	e.t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, body)
	if err != nil {
		e.t.Fatalf("new request: %v", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatalf("read body: %v", err)
	}
	return resp, string(raw)
}

func (e *testEnv) get(client *http.Client, path string) (*http.Response, string) {
	return e.request(client, http.MethodGet, path, nil, "", nil)
}

func (e *testEnv) getAnon(path string) (*http.Response, string) {
	return e.request(e.newClient(), http.MethodGet, path, nil, "", nil)
}

func (e *testEnv) postForm(client *http.Client, path string, vals url.Values) (*http.Response, string) {
	if vals == nil {
		vals = url.Values{}
	}
	return e.request(client, http.MethodPost, path, strings.NewReader(vals.Encode()), "application/x-www-form-urlencoded", nil)
}

func (e *testEnv) postJSON(client *http.Client, method, path string, payload any) (*http.Response, string) {
	body, err := json.Marshal(payload)
	if err != nil {
		e.t.Fatalf("marshal: %v", err)
	}
	return e.request(client, method, path, strings.NewReader(string(body)), "application/json", nil)
}

func (e *testEnv) createInvite(uses int, expires *string) string {
	e.t.Helper()
	code, err := generateInviteCode()
	if err != nil {
		e.t.Fatalf("generateInviteCode: %v", err)
	}
	if err := createInvite(e.db, code, nil, uses, expires, utcStamp(e.clock)); err != nil {
		e.t.Fatalf("createInvite: %v", err)
	}
	return code
}

func (e *testEnv) registerAndLogin(username, tz string) *http.Client {
	e.t.Helper()
	code := e.createInvite(1, nil)
	client := e.newClient()
	resp, body := e.postForm(client, "/register", url.Values{
		"invite_code": {code},
		"username":    {username},
		"password":    {"password123"},
		"timezone":    {tz},
	})
	if resp.StatusCode != http.StatusOK {
		e.t.Fatalf("register %s: status %d body %s", username, resp.StatusCode, body)
	}
	if resp.Request.URL.Path != "/" {
		e.t.Fatalf("register %s: landed on %s", username, resp.Request.URL.Path)
	}
	return client
}

func (e *testEnv) userByName(username string) *User {
	e.t.Helper()
	u, err := getUserByUsername(e.db.read, username)
	if err != nil {
		e.t.Fatalf("getUserByUsername(%s): %v", username, err)
	}
	return u
}

func (e *testEnv) seedUser(username, tz string, admin bool) *User {
	e.t.Helper()
	hash, err := e.app.hashPassword("password123")
	if err != nil {
		e.t.Fatalf("hashPassword: %v", err)
	}
	res, err := e.db.write.Exec(`INSERT INTO users(username, email, password_hash, timezone, is_admin, created_at)
		VALUES(?, NULL, ?, ?, ?, ?)`, username, hash, tz, boolInt(admin), utcStamp(e.clock))
	if err != nil {
		e.t.Fatalf("seedUser: %v", err)
	}
	id, _ := res.LastInsertId()
	u, err := getUserByID(e.db.read, id)
	if err != nil {
		e.t.Fatalf("getUserByID: %v", err)
	}
	return u
}

func findSessionCookie(resp *http.Response) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == "questlog_session" {
			return c
		}
	}
	return nil
}

func mustStatus(t *testing.T, resp *http.Response, want int, body string) {
	t.Helper()
	if resp.StatusCode != want {
		t.Fatalf("status = %d, want %d; body: %s", resp.StatusCode, want, truncate(body, 500))
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func mustContain(t *testing.T, body, substr string) {
	t.Helper()
	if !strings.Contains(body, substr) {
		t.Fatalf("expected body to contain %q; got: %s", substr, truncate(body, 800))
	}
}

func mustNotContain(t *testing.T, body, substr string) {
	t.Helper()
	if strings.Contains(body, substr) {
		t.Fatalf("expected body NOT to contain %q; got: %s", substr, truncate(body, 800))
	}
}

func decodeBody[T any](t *testing.T, body string) T {
	t.Helper()
	var out T
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return out
}

// rawTask inserts a task directly for bucket and ordering tests.
func (e *testEnv) rawTask(userID int64, title string, sched, due *string, sortOrder int) int64 {
	e.t.Helper()
	tx, err := e.db.write.Begin()
	if err != nil {
		e.t.Fatalf("begin: %v", err)
	}
	defer tx.Rollback()
	now := utcStamp(e.clock)
	res, err := tx.Exec(`INSERT INTO tasks(user_id, project_id, title, description_md, scheduled_date, due_date, completed_at, sort_order, created_at, updated_at)
		VALUES(?, NULL, ?, '', ?, ?, NULL, ?, ?, ?)`, userID, title, strArg(sched), strArg(due), sortOrder, now, now)
	if err != nil {
		e.t.Fatalf("insert task: %v", err)
	}
	id, _ := res.LastInsertId()
	if err := tx.Commit(); err != nil {
		e.t.Fatalf("commit: %v", err)
	}
	return id
}

func (e *testEnv) rawCompletedAt(taskID int64, completedAt *string) {
	e.t.Helper()
	if _, err := e.db.write.Exec(`UPDATE tasks SET completed_at = ? WHERE id = ?`, strArg(completedAt), taskID); err != nil {
		e.t.Fatalf("set completed_at: %v", err)
	}
}

func (e *testEnv) addStageRaw(userID, taskID int64, title string, done bool, sortOrder int) int64 {
	e.t.Helper()
	id, _, err := addStage(e.db, userID, taskID, title, utcStamp(e.clock))
	if err != nil {
		e.t.Fatalf("addStage: %v", err)
	}
	if done {
		// Set directly to avoid touching completion timestamp.
		if _, err := e.db.write.Exec(`UPDATE task_stages SET is_done = 1 WHERE id = ?`, id); err != nil {
			e.t.Fatalf("set stage done: %v", err)
		}
	}
	return id
}

func taskIDs(views []*TaskView) []int64 {
	out := make([]int64, len(views))
	for i, v := range views {
		out[i] = v.ID
	}
	return out
}

func (e *testEnv) createTaskAPI(client *http.Client, vals url.Values) int64 {
	e.t.Helper()
	resp, body := e.postForm(client, "/tasks/new", vals)
	if resp.StatusCode != http.StatusOK {
		e.t.Fatalf("create task: status %d %s", resp.StatusCode, truncate(body, 400))
	}
	path := resp.Request.URL.Path
	id, ok := pathIDFromPath("/tasks/", path)
	if !ok {
		e.t.Fatalf("create task: unexpected redirect %s", path)
	}
	return id
}

func pathIDFromPath(prefix, path string) (int64, bool) {
	if !strings.HasPrefix(path, prefix) {
		return 0, false
	}
	return formInt64(strings.TrimPrefix(path, prefix))
}
