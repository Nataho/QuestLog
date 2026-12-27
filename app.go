package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/alexedwards/argon2id"
	"github.com/alexedwards/scs/v2"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

const maxBodyBytes = 1 << 20 // 1 MiB

type App struct {
	db            *DB
	sm            *scs.SessionManager
	store         *sqliteSessionStore
	templates     map[string]*template.Template
	md            *Markdown
	now           func() time.Time
	hashParams    *argon2id.Params
	secureCookies bool
	baseURL       string
	limiter       *loginLimiter
	logger        *log.Logger
	static        http.Handler
}

type Config struct {
	BaseURL       string
	SecureCookies *bool
	ArgonMemoryKB uint32
	ArgonIters    uint32
}

func newApp(db *DB, cfg Config) (*App, error) {
	a := &App{
		db:      db,
		md:      newMarkdown(),
		now:     time.Now,
		logger:  log.New(os.Stderr, "questlog: ", log.LstdFlags),
		baseURL: strings.TrimRight(cfg.BaseURL, "/"),
	}
	params := *argon2id.DefaultParams
	if cfg.ArgonMemoryKB >= 8*1024 {
		params.Memory = cfg.ArgonMemoryKB
	}
	if cfg.ArgonIters > 0 {
		params.Iterations = cfg.ArgonIters
	}
	a.hashParams = &params

	a.secureCookies = strings.HasPrefix(a.baseURL, "https://")
	if cfg.SecureCookies != nil {
		a.secureCookies = *cfg.SecureCookies
	}

	a.store = &sqliteSessionStore{db: db.write}
	a.sm = scs.New()
	a.sm.Store = a.store
	a.sm.Lifetime = 30 * 24 * time.Hour
	a.sm.Cookie.Name = "questlog_session"
	a.sm.Cookie.Path = "/"
	a.sm.Cookie.HttpOnly = true
	a.sm.Cookie.Persist = true
	a.sm.Cookie.SameSite = http.SameSiteLaxMode
	a.sm.Cookie.Secure = a.secureCookies
	a.limiter = newLoginLimiter(15*time.Minute, 5, 50)

	a.templates = map[string]*template.Template{}
	pages := []string{"login", "register", "logout", "board", "projects", "project", "tasks", "task_form", "schedule", "subjects", "subject", "settings", "error"}
	funcs := template.FuncMap{
		"md":  func(s string) template.HTML { return a.md.Render(s) },
		"day": func(s string) string { return friendlyDayYear(s) },
		"sd":  func(p *string) string { return strVal(p) },
		"dict": func(values ...any) map[string]any {
			m := make(map[string]any, len(values)/2)
			for i := 0; i+1 < len(values); i += 2 {
				if k, ok := values[i].(string); ok {
					m[k] = values[i+1]
				}
			}
			return m
		},
	}
	for _, name := range pages {
		t, err := template.New("layout.html").Funcs(funcs).ParseFS(templateFS,
			"templates/layout.html", "templates/partials.html", "templates/"+name+".html")
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", name, err)
		}
		a.templates[name] = t
	}
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}
	a.static = http.StripPrefix("/static/", http.FileServer(http.FS(sub)))
	return a, nil
}

// Handler builds the full middleware chain and route table.
func (a *App) Handler() http.Handler {
	mux := a.routes()

	cop := http.NewCrossOriginProtection()
	if a.baseURL != "" {
		if u, err := url.Parse(a.baseURL); err == nil && u.Scheme != "" && u.Host != "" {
			_ = cop.AddTrustedOrigin(u.Scheme + "://" + u.Host)
		}
	}
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeJSONError(w, http.StatusForbidden, "cross-origin request denied")
			return
		}
		http.Error(w, "cross-origin request denied", http.StatusForbidden)
	}))

	var h http.Handler = mux
	h = a.loadUser(h)
	h = a.sm.LoadAndSave(h)
	h = maxBody(h)
	h = cop.Handler(h)
	h = a.recoverPanics(h)
	h = a.securityHeaders(h)
	return h
}

// recoverPanics logs server-side and returns a generic error page or JSON.
func (a *App) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				a.logger.Printf("panic serving %s %s: %v", r.Method, r.URL.Path, rec)
				if strings.HasPrefix(r.URL.Path, "/api/") {
					writeJSONError(w, http.StatusInternalServerError, "internal error")
					return
				}
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (a *App) routes() *http.ServeMux {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /login", a.handleLoginGet)
	mux.HandleFunc("POST /login", a.handleLoginPost)
	mux.HandleFunc("GET /register", a.handleRegisterGet)
	mux.HandleFunc("POST /register", a.handleRegisterPost)
	mux.HandleFunc("GET /logout", a.handleLogoutGet)
	mux.HandleFunc("POST /logout", a.handleLogoutPost)
	mux.HandleFunc("GET /healthz", a.handleHealthz)

	mux.HandleFunc("GET /{$}", a.handleBoard)

	mux.HandleFunc("GET /projects", a.handleProjects)
	mux.HandleFunc("POST /projects", a.handleProjectsPost)
	mux.HandleFunc("GET /projects/{id}", a.handleProject)
	mux.HandleFunc("POST /projects/{id}", a.handleProjectPost)

	mux.HandleFunc("GET /tasks", a.handleTasks)
	mux.HandleFunc("GET /tasks/new", a.handleTaskNewGet)
	mux.HandleFunc("POST /tasks/new", a.handleTaskNewPost)
	mux.HandleFunc("GET /tasks/{id}", a.handleTaskGet)
	mux.HandleFunc("POST /tasks/{id}", a.handleTaskPost)

	mux.HandleFunc("GET /schedule", a.handleSchedule)
	mux.HandleFunc("POST /schedule", a.handleSchedulePost)

	mux.HandleFunc("GET /subjects", a.handleSubjects)
	mux.HandleFunc("POST /subjects", a.handleSubjectsPost)
	mux.HandleFunc("GET /subjects/{id}", a.handleSubject)
	mux.HandleFunc("POST /subjects/{id}", a.handleSubjectPost)

	mux.HandleFunc("GET /settings", a.handleSettings)
	mux.HandleFunc("POST /settings", a.handleSettingsPost)
	mux.HandleFunc("GET /settings/export.json", a.handleSettingsExport)

	mux.HandleFunc("GET /export/schedule.ics", a.handleExportSchedule)
	mux.HandleFunc("GET /export/deadlines.ics", a.handleExportDeadlines)

	mux.HandleFunc("PATCH /api/stages/{id}", a.handleAPIStagePatch)
	mux.HandleFunc("PATCH /api/tasks/{id}/complete", a.handleAPIComplete)
	mux.HandleFunc("PATCH /api/tasks/{id}/reschedule", a.handleAPIReschedule)
	mux.HandleFunc("POST /api/tasks/quick", a.handleAPIQuickAdd)

	mux.Handle("GET /static/", a.static)
	return mux
}

func (a *App) requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return true
	}
	return strings.HasPrefix(a.baseURL, "https://")
}

func (a *App) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https:")
		if a.requestIsHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

func maxBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch:
			r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

type ctxKey int

const userCtxKey ctxKey = 1

func currentUser(r *http.Request) *User {
	u, _ := r.Context().Value(userCtxKey).(*User)
	return u
}

// loadUser resolves the session's user_id into a fresh User and enforces
// authentication on every non-public route.
func (a *App) loadUser(next http.Handler) http.Handler {
	// Public paths that never require a logged-in user.
	isPublic := func(path string) bool {
		switch path {
		case "/login", "/register", "/logout", "/healthz":
			return true
		}
		return strings.HasPrefix(path, "/static/")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var u *User
		if id := a.sm.GetInt64(r.Context(), "user_id"); id > 0 {
			if found, err := getUserByID(a.db.read, id); err == nil {
				u = found
			} else {
				_ = a.sm.Destroy(r.Context())
			}
		}
		if u != nil {
			r = r.WithContext(context.WithValue(r.Context(), userCtxKey, u))
		} else if !isPublic(r.URL.Path) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeJSONError(w, http.StatusUnauthorized, "authentication required")
				return
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------- views & rendering

type Base struct {
	Title        string
	Nav          string
	User         *User
	Today        string
	TodayLabel   string
	TodayWeekday string
	TZ           string
}

func (a *App) base(r *http.Request, title, nav string) Base {
	u := currentUser(r)
	b := Base{Title: title, Nav: nav, User: u}
	if u != nil {
		day := dayInfoAt(a.now(), u.Timezone)
		b.Today = day.Today
		b.TodayLabel = parseDay(day.Today).Format("Monday, January 2")
		b.TodayWeekday = weekdayToken(parseDay(day.Today).Weekday())
		b.TZ = u.Timezone
	}
	return b
}

type ErrorPage struct {
	Base
	Code    int
	Message string
}

func (a *App) renderPage(w http.ResponseWriter, r *http.Request, name string, data any) {
	t, ok := a.templates[name]
	if !ok {
		a.logger.Printf("unknown template %q", name)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", data); err != nil {
		a.logger.Printf("render %s: %v", name, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func (a *App) renderStatus(w http.ResponseWriter, r *http.Request, status int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	t, ok := a.templates[name]
	if !ok {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", data); err != nil {
		a.logger.Printf("render %s: %v", name, err)
		return
	}
	_, _ = w.Write(buf.Bytes())
}

func (a *App) renderError(w http.ResponseWriter, r *http.Request, status int, msg string) {
	a.renderStatus(w, r, status, "error", ErrorPage{
		Base:    a.base(r, fmt.Sprintf("%d", status), ""),
		Code:    status,
		Message: msg,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// decodeJSON decodes a single JSON object from the request body.
func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("unexpected trailing JSON")
	}
	return nil
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func formInt64(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v <= 0 {
		return 0, false
	}
	return v, true
}

func formInt(s string, def int) int {
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return v
}

// parseOptionalDate returns nil for empty input, an error for malformed dates.
func parseOptionalDate(s string) (*string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if !validDay(s) {
		return nil, errors.New("dates must be YYYY-MM-DD")
	}
	return &s, nil
}

func (a *App) handleHealthz(w http.ResponseWriter, r *http.Request) {
	var one int
	if err := a.db.read.QueryRowContext(r.Context(), `SELECT 1`).Scan(&one); err != nil {
		http.Error(w, "unhealthy", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}
