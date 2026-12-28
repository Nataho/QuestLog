package main

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/alexedwards/argon2id"
)

// ---------------------------------------------------------------- password hashing

func (a *App) hashPassword(password string) (string, error) {
	return argon2id.CreateHash(password, a.hashParams)
}

func (a *App) checkPassword(password, hash string) bool {
	ok, err := argon2id.ComparePasswordAndHash(password, hash)
	return err == nil && ok
}

// ---------------------------------------------------------------- login limiter

type loginLimiter struct {
	mu        sync.Mutex
	window    time.Duration
	userMax   int
	globalMax int
	users     map[string][]time.Time
	global    []time.Time
}

func newLoginLimiter(window time.Duration, userMax, globalMax int) *loginLimiter {
	return &loginLimiter{
		window:    window,
		userMax:   userMax,
		globalMax: globalMax,
		users:     map[string][]time.Time{},
	}
}

func pruneTimes(ts []time.Time, cutoff time.Time) []time.Time {
	out := ts[:0]
	for _, t := range ts {
		if t.After(cutoff) {
			out = append(out, t)
		}
	}
	return out
}

func (l *loginLimiter) blocked(username string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-l.window)
	key := strings.ToLower(strings.TrimSpace(username))
	l.users[key] = pruneTimes(l.users[key], cutoff)
	l.global = pruneTimes(l.global, cutoff)
	return len(l.users[key]) >= l.userMax || len(l.global) >= l.globalMax
}

func (l *loginLimiter) fail(username string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := strings.ToLower(strings.TrimSpace(username))
	l.users[key] = append(l.users[key], now)
	l.global = append(l.global, now)
}

func (l *loginLimiter) reset(username string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.users, strings.ToLower(strings.TrimSpace(username)))
}

// ---------------------------------------------------------------- invites

// 32 unambiguous characters: crypto/rand bytes map onto it without modulo bias.
const inviteAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func generateInviteCode() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = inviteAlphabet[int(b[i])%len(inviteAlphabet)]
	}
	return string(b[:4]) + "-" + string(b[4:]), nil
}

func inviteUsable(db *DB, code string, now string) bool {
	code = strings.TrimSpace(code)
	if code == "" {
		return false
	}
	var maxUses, used int
	var expires sql.NullString
	err := db.read.QueryRow(`SELECT max_uses, used_count, expires_at FROM invite_codes WHERE code = ? COLLATE NOCASE`, code).
		Scan(&maxUses, &used, &expires)
	if err != nil {
		return false
	}
	if expires.Valid && expires.String != "" && expires.String <= now {
		return false
	}
	return used < maxUses
}

// ---------------------------------------------------------------- pages

type LoginPage struct {
	Base
	Error    string
	Username string
	Invite   string
}

type RegisterPage struct {
	Base
	Error      string
	InviteCode string
	InviteOK   bool
	Username   string
	Email      string
	Timezone   string
	Timezones  []string
}

type LogoutPage struct {
	Base
}

var usernameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{3,32}$`)

func validEmail(s string) bool {
	if len(s) > 254 || strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	at := strings.IndexByte(s, '@')
	if at <= 0 || at != strings.LastIndexByte(s, '@') || at == len(s)-1 {
		return false
	}
	domain := s[at+1:]
	return strings.Contains(domain, ".") && !strings.HasPrefix(domain, ".") && !strings.HasSuffix(domain, ".")
}

func (a *App) handleLoginGet(w http.ResponseWriter, r *http.Request) {
	if currentUser(r) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	page := LoginPage{Base: a.base(r, "Sign in", "login")}
	page.Invite = r.URL.Query().Get("invite")
	a.renderPage(w, r, "login", page)
}

func (a *App) handleLoginPost(w http.ResponseWriter, r *http.Request) {
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	now := a.now().UTC()

	page := LoginPage{Base: a.base(r, "Sign in", "login"), Username: username}
	if a.limiter.blocked(username, now) {
		page.Error = "Too many sign-in attempts. Please wait a few minutes and try again."
		a.renderStatus(w, r, http.StatusTooManyRequests, "login", page)
		return
	}

	user, err := getUserByUsername(a.db.read, username)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			a.logger.Printf("login lookup: %v", err)
		}
		a.limiter.fail(username, now)
		page.Error = "Invalid username or password."
		a.renderStatus(w, r, http.StatusUnauthorized, "login", page)
		return
	}
	if !a.checkPassword(password, user.PasswordHash) {
		a.limiter.fail(username, now)
		page.Error = "Invalid username or password."
		a.renderStatus(w, r, http.StatusUnauthorized, "login", page)
		return
	}

	a.limiter.reset(username)
	if err := a.sm.RenewToken(r.Context()); err != nil {
		a.logger.Printf("renew token: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not start your session. Please try again.")
		return
	}
	a.sm.Put(r.Context(), "user_id", user.ID)
	if err := ensureRecurringOccurrences(a.db, user, a.now()); err != nil {
		a.logger.Printf("recurring occurrences on login: %v", err)
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a *App) handleRegisterGet(w http.ResponseWriter, r *http.Request) {
	if currentUser(r) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	page := RegisterPage{
		Base:       a.base(r, "Join with a Guild Invite", "register"),
		InviteCode: code,
		Timezone:   "Asia/Manila",
		Timezones:  commonTimezones,
		InviteOK:   inviteUsable(a.db, code, utcStamp(a.now())),
	}
	a.renderPage(w, r, "register", page)
}

func (a *App) handleRegisterPost(w http.ResponseWriter, r *http.Request) {
	if currentUser(r) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	now := a.now().UTC()
	nowStr := utcStamp(now)
	code := strings.TrimSpace(r.FormValue("invite_code"))
	username := strings.TrimSpace(r.FormValue("username"))
	email := strings.TrimSpace(r.FormValue("email"))
	tz := strings.TrimSpace(r.FormValue("timezone"))
	password := r.FormValue("password")
	if tz == "" {
		tz = "Asia/Manila"
	}

	page := RegisterPage{
		Base:       a.base(r, "Join with a Guild Invite", "register"),
		InviteCode: code, Username: username, Email: email, Timezone: tz,
		Timezones: commonTimezones,
		InviteOK:  inviteUsable(a.db, code, nowStr),
	}
	fail := func(status int, msg string) {
		page.Error = msg
		a.renderStatus(w, r, status, "register", page)
	}

	switch {
	case code == "":
		fail(http.StatusBadRequest, "A Guild Invite code is required to join.")
		return
	case !usernameRe.MatchString(username):
		fail(http.StatusBadRequest, "Username must be 3-32 characters using letters, numbers, dots, dashes, or underscores.")
		return
	case email != "" && !validEmail(email):
		fail(http.StatusBadRequest, "Please enter a valid email address or leave it blank.")
		return
	case len(password) < 8:
		fail(http.StatusBadRequest, "Password must be at least 8 characters.")
		return
	case len(password) > 200:
		fail(http.StatusBadRequest, "Password is too long.")
		return
	case !validTimezone(tz):
		fail(http.StatusBadRequest, "Please choose a valid timezone.")
		return
	}

	// Hash before opening the write transaction so the single writer is not held during Argon2id.
	hash, err := a.hashPassword(password)
	if err != nil {
		a.logger.Printf("hash password: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not create your account. Please try again.")
		return
	}

	tx, err := a.db.write.Begin()
	if err != nil {
		a.logger.Printf("register begin: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not create your account. Please try again.")
		return
	}
	defer tx.Rollback()

	var invID int64
	var maxUses, used int
	var expires sql.NullString
	err = tx.QueryRow(`SELECT id, max_uses, used_count, expires_at FROM invite_codes WHERE code = ? COLLATE NOCASE`, code).
		Scan(&invID, &maxUses, &used, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		fail(http.StatusBadRequest, "That Guild Invite is invalid, expired, or has no uses left.")
		return
	}
	if err != nil {
		a.logger.Printf("register invite lookup: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not create your account. Please try again.")
		return
	}
	if (expires.Valid && expires.String != "" && expires.String <= nowStr) || used >= maxUses {
		fail(http.StatusBadRequest, "That Guild Invite is invalid, expired, or has no uses left.")
		return
	}
	if _, err := tx.Exec(`UPDATE invite_codes SET used_count = used_count + 1 WHERE id = ?`, invID); err != nil {
		a.logger.Printf("register invite increment: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not create your account. Please try again.")
		return
	}
	var userCount int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&userCount); err != nil {
		a.logger.Printf("register user count: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not create your account. Please try again.")
		return
	}
	var emailArg any
	if email != "" {
		emailArg = email
	}
	res, err := tx.Exec(`INSERT INTO users(username, email, password_hash, timezone, is_admin, created_at)
		VALUES(?, ?, ?, ?, ?, ?)`, username, emailArg, hash, tz, boolInt(userCount == 0), nowStr)
	if err != nil {
		if isUniqueErr(err) {
			fail(http.StatusConflict, "That username or email is already taken.")
			return
		}
		a.logger.Printf("register insert: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not create your account. Please try again.")
		return
	}
	userID, err := res.LastInsertId()
	if err != nil {
		a.renderError(w, r, http.StatusInternalServerError, "Could not create your account. Please try again.")
		return
	}
	if err := tx.Commit(); err != nil {
		a.logger.Printf("register commit: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not create your account. Please try again.")
		return
	}

	if err := a.sm.RenewToken(r.Context()); err != nil {
		a.logger.Printf("renew token: %v", err)
	}
	a.sm.Put(r.Context(), "user_id", userID)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a *App) handleLogoutGet(w http.ResponseWriter, r *http.Request) {
	a.renderPage(w, r, "logout", LogoutPage{Base: a.base(r, "Log out", "")})
}

func (a *App) handleLogoutPost(w http.ResponseWriter, r *http.Request) {
	if err := a.sm.Destroy(r.Context()); err != nil {
		a.logger.Printf("logout: %v", err)
	}
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
