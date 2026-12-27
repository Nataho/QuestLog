package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestRegisterInviteOnlyFlow(t *testing.T) {
	e := newTestEnv(t)
	client := e.newClient()

	// No invite / unknown invite.
	resp, body := e.postForm(client, "/register", url.Values{"username": {"noinvite"}, "password": {"password123"}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "Guild Invite code is required")

	resp, body = e.postForm(client, "/register", url.Values{"invite_code": {"AAAA-BBBB"}, "username": {"noinvite"}, "password": {"password123"}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "invalid, expired, or has no uses left")
	if _, err := getUserByUsername(e.db.read, "noinvite"); err == nil {
		t.Fatal("user created without valid invite")
	}

	// Expired invite.
	expired := utcStamp(e.clock.Add(-time.Hour))
	expCode := e.createInvite(5, &expired)
	resp, body = e.postForm(client, "/register", url.Values{"invite_code": {expCode}, "username": {"latecomer"}, "password": {"password123"}})
	mustStatus(t, resp, http.StatusBadRequest, body)

	// GET register with bad invite shows warning; valid invite does not.
	resp, body = e.getAnon("/register?code=" + expCode)
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "does not look usable")

	code := e.createInvite(2, nil)
	resp, body = e.getAnon("/register?code=" + code)
	mustStatus(t, resp, http.StatusOK, body)
	mustNotContain(t, body, "does not look usable")

	// Validation failures do not consume invite uses.
	resp, body = e.postForm(client, "/register", url.Values{"invite_code": {code}, "username": {"x"}, "password": {"password123"}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	resp, body = e.postForm(client, "/register", url.Values{"invite_code": {code}, "username": {"validname"}, "password": {"short"}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	resp, body = e.postForm(client, "/register", url.Values{"invite_code": {code}, "username": {"validname"}, "password": {"password123"}, "timezone": {"Mars/Olympus"}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	resp, body = e.postForm(client, "/register", url.Values{"invite_code": {code}, "username": {"validname"}, "password": {"password123"}, "email": {"not-an-email"}})
	mustStatus(t, resp, http.StatusBadRequest, body)

	// First successful registration becomes admin; invite can be used twice total.
	first := e.newClient()
	resp, body = e.postForm(first, "/register", url.Values{
		"invite_code": {code}, "username": {"Founder"}, "password": {"password123"}, "timezone": {"Asia/Manila"},
	})
	mustStatus(t, resp, http.StatusOK, body)
	if resp.Request.URL.Path != "/" {
		t.Fatalf("register landed on %s", resp.Request.URL.Path)
	}
	mustContain(t, body, "Quest Board")
	founder := e.userByName("Founder")
	if !founder.IsAdmin {
		t.Fatal("first registered user should be admin")
	}

	second := e.newClient()
	resp, body = e.postForm(second, "/register", url.Values{
		"invite_code": {code}, "username": {"member"}, "password": {"password123"}, "timezone": {"Asia/Manila"},
	})
	mustStatus(t, resp, http.StatusOK, body)
	if e.userByName("member").IsAdmin {
		t.Fatal("second user must not be admin")
	}

	// Third use exceeds max_uses.
	third := e.newClient()
	resp, body = e.postForm(third, "/register", url.Values{
		"invite_code": {code}, "username": {"third"}, "password": {"password123"},
	})
	mustStatus(t, resp, http.StatusBadRequest, body)

	// Duplicate username (case-insensitive) is rejected and does not consume a use.
	code2 := e.createInvite(2, nil)
	dup := e.newClient()
	resp, body = e.postForm(dup, "/register", url.Values{
		"invite_code": {code2}, "username": {"founder"}, "password": {"password123"},
	})
	mustStatus(t, resp, http.StatusConflict, body)
	mustContain(t, body, "already taken")
	if !inviteUsable(e.db, code2, utcStamp(e.clock)) {
		t.Fatal("failed duplicate registration consumed invite use")
	}
	// Invite usage counter reflects two uses.
	var used int
	if err := e.db.read.QueryRow(`SELECT used_count FROM invite_codes WHERE code = ?`, code).Scan(&used); err != nil {
		t.Fatalf("invite lookup: %v", err)
	}
	if used != 2 {
		t.Fatalf("invite used_count = %d, want 2", used)
	}
}

func TestLoginLogoutCookiesAndRateLimit(t *testing.T) {
	e := newTestEnv(t)
	reg := e.registerAndLogin("alice", "Asia/Manila")
	_ = reg
	e.registerAndLogin("bob", "Asia/Manila")

	anon := e.newClient()
	// Wrong password and unknown user get the same generic message.
	resp, body := e.postForm(anon, "/login", url.Values{"username": {"alice"}, "password": {"wrong-password"}})
	mustStatus(t, resp, http.StatusUnauthorized, body)
	mustContain(t, body, "Invalid username or password.")
	resp, body = e.postForm(anon, "/login", url.Values{"username": {"nobody"}, "password": {"wrong-password"}})
	mustStatus(t, resp, http.StatusUnauthorized, body)
	mustContain(t, body, "Invalid username or password.")
	mustNotContain(t, body, "no such user")

	// Per-username throttle: 5 failures block even the correct password.
	for i := 0; i < 3; i++ {
		e.postForm(anon, "/login", url.Values{"username": {"alice"}, "password": {"wrong"}})
	}
	// That makes 4 failures for alice including the first; 5th triggers block on next attempt.
	e.postForm(anon, "/login", url.Values{"username": {"alice"}, "password": {"wrong"}})
	resp, body = e.postForm(anon, "/login", url.Values{"username": {"alice"}, "password": {"password123"}})
	mustStatus(t, resp, http.StatusTooManyRequests, body)
	mustContain(t, body, "Too many sign-in attempts")

	// Another username is unaffected by alice's per-user bucket.
	bobClient := e.newClient()
	bobClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, body = e.postForm(bobClient, "/login", url.Values{"username": {"bob"}, "password": {"password123"}})
	mustStatus(t, resp, http.StatusSeeOther, body)
	if loc := resp.Header.Get("Location"); loc != "/" {
		t.Fatalf("login Location = %q", loc)
	}
	// Session cookie attributes: HttpOnly, SameSite=Lax, Path=/, not Secure on http.
	var sessionCookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "questlog_session" {
			sessionCookie = c
		}
	}
	if sessionCookie == nil {
		t.Fatal("no session cookie set on login")
	}
	if !sessionCookie.HttpOnly || sessionCookie.SameSite != http.SameSiteLaxMode || sessionCookie.Path != "/" {
		t.Fatalf("cookie attrs: HttpOnly=%v SameSite=%v Path=%q", sessionCookie.HttpOnly, sessionCookie.SameSite, sessionCookie.Path)
	}
	if sessionCookie.Secure {
		t.Fatal("cookie should not be Secure on plain http app")
	}
	if cookieIsSessionValid(t, e, bobClient) == false {
		t.Fatal("login session cookie not accepted")
	}

	// Once the window passes, alice can log in again.
	e.clock = e.clock.Add(16 * time.Minute)
	aliceClient := e.newClient()
	resp, body = e.postForm(aliceClient, "/login", url.Values{"username": {"alice"}, "password": {"password123"}})
	mustStatus(t, resp, http.StatusOK, body)

	// GET /logout never destroys the session.
	resp, body = e.get(aliceClient, "/logout")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Log out?")
	resp, body = e.get(aliceClient, "/")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Quest Board")

	// POST /logout destroys it.
	resp, body = e.postForm(aliceClient, "/logout", nil)
	mustStatus(t, resp, http.StatusOK, body)
	if resp.Request.URL.Path != "/login" {
		t.Fatalf("logout landed on %s", resp.Request.URL.Path)
	}
	resp, body = e.get(aliceClient, "/")
	mustStatus(t, resp, http.StatusOK, body)
	if resp.Request.URL.Path != "/login" {
		t.Fatalf("after logout, / landed on %s, want /login", resp.Request.URL.Path)
	}

	// Cookies are Secure only when the request itself is HTTPS.
	httpsEnv := newTestEnvWithConfig(t, Config{PublicURL: "https://questlog.example.ts.net", ArgonMemoryKB: 8 * 1024, ArgonIters: 1})
	httpsEnv.seedUser("secureuser", "Asia/Manila", false)
	c := httpsEnv.newClient()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	// Plain HTTP to the local host stays non-Secure even with a public HTTPS origin configured.
	resp, body = httpsEnv.postForm(c, "/login", url.Values{"username": {"secureuser"}, "password": {"password123"}})
	mustStatus(t, resp, http.StatusSeeOther, body)
	ck := findSessionCookie(resp)
	if ck == nil || ck.Secure {
		t.Fatalf("plain HTTP login cookie = %+v, want non-Secure session cookie", ck)
	}
	if hsts := resp.Header.Get("Strict-Transport-Security"); hsts != "" {
		t.Fatalf("plain HTTP response should not send HSTS, got %q", hsts)
	}
	// Behind Funnel / reverse proxy: X-Forwarded-Proto https marks the cookie Secure and sends HSTS.
	c2 := httpsEnv.newClient()
	c2.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	loginBody := url.Values{"username": {"secureuser"}, "password": {"password123"}}.Encode()
	resp, body = httpsEnv.request(c2, http.MethodPost, "/login", strings.NewReader(loginBody), "application/x-www-form-urlencoded",
		map[string]string{"X-Forwarded-Proto": "https"})
	mustStatus(t, resp, http.StatusSeeOther, body)
	ck = findSessionCookie(resp)
	if ck == nil || !ck.Secure {
		t.Fatalf("forwarded HTTPS login cookie = %+v, want Secure session cookie", ck)
	}
	if hsts := resp.Header.Get("Strict-Transport-Security"); hsts != "max-age=31536000; includeSubDomains" {
		t.Fatalf("forwarded HTTPS HSTS = %q", hsts)
	}
}

// cookieIsSessionValid checks the client's cookie jar by loading an authenticated page.
func cookieIsSessionValid(t *testing.T, e *testEnv, client *http.Client) bool {
	t.Helper()
	resp, _ := e.get(client, "/")
	return resp.StatusCode == http.StatusOK && resp.Request.URL.Path == "/"
}

func TestSettingsProfilePasswordAdminAndExport(t *testing.T) {
	e := newTestEnv(t)
	client := e.registerAndLogin("adminuser", "Asia/Manila")
	admin := e.userByName("adminuser")

	// Admin sees invite manager and export.
	resp, body := e.get(client, "/settings")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Guild Invites")
	mustContain(t, body, "Download JSON Backup")
	mustContain(t, body, "Admin")

	// Invalid timezone rejected.
	resp, body = e.postForm(client, "/settings", url.Values{"action": {"profile"}, "timezone": {"Nowhere/Bad"}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "valid IANA timezone")

	// Valid profile update persists and prefills schedule defaults.
	resp, body = e.postForm(client, "/settings", url.Values{
		"action": {"profile"}, "timezone": {"UTC"},
		"default_term_start": {"2026-01-05"}, "default_term_end": {"2026-05-15"},
	})
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Adventurer profile saved.")
	u := e.userByName("adminuser")
	if u.Timezone != "UTC" || strVal(u.DefaultTermStart) != "2026-01-05" || strVal(u.DefaultTermEnd) != "2026-05-15" {
		t.Fatalf("profile not saved: %+v", u)
	}
	resp, body = e.get(client, "/schedule")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, `name="term_start" value="2026-01-05"`)
	mustContain(t, body, `name="term_end" value="2026-05-15"`)

	// Term end before start rejected.
	resp, body = e.postForm(client, "/settings", url.Values{"action": {"profile"}, "timezone": {"UTC"}, "default_term_start": {"2026-05-15"}, "default_term_end": {"2026-01-05"}})
	mustStatus(t, resp, http.StatusBadRequest, body)

	// Timezone drives "today": clock is 2026-12-27 04:00 UTC -> Dec 26 in Honolulu.
	resp, body = e.postForm(client, "/settings", url.Values{"action": {"profile"}, "timezone": {"Pacific/Honolulu"}})
	mustStatus(t, resp, http.StatusOK, body)
	resp, body = e.get(client, "/")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Saturday, December 26")
	resp, body = e.postJSON(client, http.MethodPost, "/api/tasks/quick", map[string]any{"title": "Honolulu quest"})
	mustStatus(t, resp, http.StatusCreated, body)
	created := decodeBody[map[string]any](t, body)
	if created["scheduled_date"] != "2026-12-26" {
		t.Fatalf("quick add scheduled_date = %v, want 2026-12-26 (Honolulu today)", created["scheduled_date"])
	}
	// Move back to Manila: the same quest is now missed (scheduled yesterday).
	resp, body = e.postForm(client, "/settings", url.Values{"action": {"profile"}, "timezone": {"Asia/Manila"}})
	mustStatus(t, resp, http.StatusOK, body)
	resp, body = e.get(client, "/")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Overdue Quests")
	mustContain(t, body, "Missed Dec 26")
	mustContain(t, body, "Reclaim for Today")

	// Password change validations.
	resp, body = e.postForm(client, "/settings", url.Values{"action": {"password"}, "current_password": {"wrong"}, "new_password": {"newpassword1"}, "confirm_password": {"newpassword1"}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "Current password is incorrect.")
	resp, body = e.postForm(client, "/settings", url.Values{"action": {"password"}, "current_password": {"password123"}, "new_password": {"newpassword1"}, "confirm_password": {"different1"}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "do not match")
	resp, body = e.postForm(client, "/settings", url.Values{"action": {"password"}, "current_password": {"password123"}, "new_password": {"short"}, "confirm_password": {"short"}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	resp, body = e.postForm(client, "/settings", url.Values{"action": {"password"}, "current_password": {"password123"}, "new_password": {"newpassword1"}, "confirm_password": {"newpassword1"}})
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Password updated.")
	loginTry := e.newClient()
	resp, body = e.postForm(loginTry, "/login", url.Values{"username": {"adminuser"}, "password": {"password123"}})
	mustStatus(t, resp, http.StatusUnauthorized, body)
	resp, body = e.postForm(loginTry, "/login", url.Values{"username": {"adminuser"}, "password": {"newpassword1"}})
	mustStatus(t, resp, http.StatusOK, body)

	// Admin creates an invite through the UI and a new member registers with it.
	resp, body = e.postForm(client, "/settings", url.Values{"action": {"invite_create"}, "max_uses": {"2"}, "expires_days": {"7"}})
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Guild Invite created.")
	invites, err := listInvites(e.db)
	if err != nil || len(invites) == 0 {
		t.Fatalf("listInvites: %v %v", invites, err)
	}
	newCode := invites[0].Code
	if invites[0].MaxUses != 2 || invites[0].ExpiresAt == nil || invites[0].CreatedBy == nil || *invites[0].CreatedBy != admin.ID {
		t.Fatalf("created invite fields wrong: %+v", invites[0])
	}
	memberClient := e.newClient()
	resp, body = e.postForm(memberClient, "/register", url.Values{"invite_code": {newCode}, "username": {"member"}, "password": {"password123"}, "timezone": {"Asia/Manila"}})
	mustStatus(t, resp, http.StatusOK, body)
	member := e.userByName("member")
	if member.IsAdmin {
		t.Fatal("member should not be admin")
	}

	// Member cannot see or use Guild Invite manager.
	resp, body = e.get(memberClient, "/settings")
	mustStatus(t, resp, http.StatusOK, body)
	mustNotContain(t, body, "Guild Invites")
	resp, body = e.postForm(memberClient, "/settings", url.Values{"action": {"invite_create"}, "max_uses": {"5"}, "expires_days": {"1"}})
	mustStatus(t, resp, http.StatusForbidden, body)
	resp, body = e.postForm(memberClient, "/settings", url.Values{"action": {"invite_delete"}, "invite_id": {itoa(int(invites[0].ID))}})
	mustStatus(t, resp, http.StatusForbidden, body)
	if _, err := listInvites(e.db); err != nil {
		t.Fatalf("invites: %v", err)
	}

	// Revoke works for admin.
	resp, body = e.postForm(client, "/settings", url.Values{"action": {"invite_delete"}, "invite_id": {itoa(int(invites[0].ID))}})
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, "Guild Invite revoked.")
	if inviteUsable(e.db, newCode, utcStamp(e.clock)) {
		t.Fatal("revoked invite still usable")
	}

	// JSON backup export contains own data and never password hashes.
	now := utcStamp(e.clock)
	sid, _ := createSubject(e.db, admin.ID, "CS 101", "Data Structures", "#1F6FEB", now)
	pid, _ := createProject(e.db, admin.ID, "Capstone", "**Brief**", nil, 0, []int64{sid}, now)
	due := "2026-12-31"
	tid, _ := createTask(e.db, admin.ID, TaskInput{Title: "Export me", ProjectID: &pid, DueDate: &due, SubjectIDs: []int64{sid}}, now)
	e.addStageRaw(admin.ID, tid, "Step one", false, 0)
	_, _ = createBlock(e.db, admin.ID, BlockInput{SubjectID: &sid, Title: "Lecture", DaysOfWeek: "MO", StartTime: "09:00", EndTime: "10:00", TermStart: "2026-01-05", TermEnd: "2026-05-15"}, now)

	resp, body = e.get(client, "/settings/export.json")
	mustStatus(t, resp, http.StatusOK, body)
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("export content-type = %q", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, `filename="questlog-backup-2026-12-27.json"`) {
		t.Fatalf("export disposition = %q", cd)
	}
	if strings.Contains(body, "password_hash") || strings.Contains(body, "argon2id") || strings.Contains(body, "password123") || strings.Contains(body, "newpassword1") {
		t.Fatal("export leaked password material")
	}
	backup := decodeBody[exportBackup](t, body)
	if backup.Format != "questlog-backup" || backup.Version != 1 || backup.User.Username != "adminuser" {
		t.Fatalf("backup header wrong: %+v", backup)
	}
	if len(backup.Subjects) != 1 || backup.Subjects[0].Code != "CS 101" {
		t.Fatalf("backup subjects: %+v", backup.Subjects)
	}
	if len(backup.Projects) != 1 || backup.Projects[0].Title != "Capstone" || len(backup.Projects[0].SubjectIDs) != 1 {
		t.Fatalf("backup projects: %+v", backup.Projects)
	}
	if len(backup.Tasks) != 2 { // quick "Honolulu quest" + "Export me"
		t.Fatalf("backup tasks count = %d: %+v", len(backup.Tasks), backup.Tasks)
	}
	foundStaged := false
	for _, tk := range backup.Tasks {
		if tk.Title == "Export me" {
			foundStaged = true
			if len(tk.Stages) != 1 || tk.Stages[0].Title != "Step one" || len(tk.SubjectIDs) != 1 {
				t.Fatalf("staged export task wrong: %+v", tk)
			}
		}
	}
	if !foundStaged {
		t.Fatal("staged task missing from export")
	}
	if len(backup.ScheduleBlock) != 1 || backup.ScheduleBlock[0].Title != "Lecture" {
		t.Fatalf("backup blocks: %+v", backup.ScheduleBlock)
	}

	// Member export has none of admin's data.
	resp, body = e.get(memberClient, "/settings/export.json")
	mustStatus(t, resp, http.StatusOK, body)
	mustNotContain(t, body, "Export me")
	mustNotContain(t, body, "Capstone")
	mustNotContain(t, body, "Lecture")
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("member export JSON: %v", err)
	}
}
