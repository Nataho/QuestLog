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
	"net"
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
	db             *DB
	sm             *scs.SessionManager
	store          *sqliteSessionStore
	templates      map[string]*template.Template
	md             *Markdown
	now            func() time.Time
	hashParams     *argon2id.Params
	secureOverride *bool
	publicOrigins  []string
	publicHosts    map[string]bool
	limiter        *loginLimiter
	logger         *log.Logger
	static         http.Handler
}

type Config struct {
	// PublicURL is the optional public HTTPS origin (e.g. a Tailscale Funnel
	// hostname). Requests to that host are treated as HTTPS and the origin is
	// trusted for CSRF checks. Local HTTP access works without it.
	PublicURL string
	// BaseURL is the legacy name for the same setting; if both are set, both
	// origins are trusted.
	BaseURL string
	// SecureCookies forces the session cookie Secure flag on (true) or off
	// (false); nil means decide per request from the actual protocol.
	SecureCookies *bool
	ArgonMemoryKB uint32
	ArgonIters    uint32
}

// hostKey normalizes a Host header or URL host for comparison, dropping
// trailing dots and default HTTP/HTTPS ports.
func hostKey(hostport string) string {
	hostport = strings.ToLower(strings.TrimSpace(hostport))
	if hostport == "" {
		return ""
	}
	if h, p, err := net.SplitHostPort(hostport); err == nil {
		h = strings.TrimSuffix(h, ".")
		if p == "80" || p == "443" {
			return h
		}
		return net.JoinHostPort(h, p)
	}
	return strings.TrimSuffix(strings.Trim(hostport, "[]"), ".")
}

// parseOrigin validates an http(s) origin and returns its canonical origin,
// normalized host key, and whether it is HTTPS.
func parseOrigin(raw string) (origin, host string, https bool, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "", false, false
	}
	if strings.ContainsAny(u.Host, "<>\"'\\ \t\r\n") || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", "", false, false
	}
	hostname := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if hostname == "" {
		return "", "", false, false
	}
	https = u.Scheme == "https"
	port := u.Port()
	host = hostKey(u.Host)
	originHost := hostname
	if strings.Contains(hostname, ":") {
		originHost = "[" + hostname + "]"
	}
	origin = u.Scheme + "://" + originHost
	if port != "" && !((https && port == "443") || (!https && port == "80")) {
		origin += ":" + port
	}
	return origin, host, https, true
}

func newApp(db *DB, cfg Config) (*App, error) {
	a := &App{
		db:             db,
		md:             newMarkdown(),
		now:            time.Now,
		logger:         log.New(os.Stderr, "questlog: ", log.LstdFlags),
		secureOverride: cfg.SecureCookies,
		publicHosts:    map[string]bool{},
	}
	for _, raw := range []string{cfg.PublicURL, cfg.BaseURL} {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		origin, host, https, ok := parseOrigin(raw)
		if !ok {
			a.logger.Printf("ignoring invalid PUBLIC_URL/BASE_URL %q", raw)
			continue
		}
		duplicate := false
		for _, existing := range a.publicOrigins {
			if existing == origin {
				duplicate = true
				break
			}
		}
		if !duplicate {
			a.publicOrigins = append(a.publicOrigins, origin)
		}
		if https {
			a.publicHosts[host] = true
		}
	}
	params := *argon2id.DefaultParams
	if cfg.ArgonMemoryKB >= 8*1024 {
		params.Memory = cfg.ArgonMemoryKB
	}
	if cfg.ArgonIters > 0 {
		params.Iterations = cfg.ArgonIters
	}
	a.hashParams = &params

	a.store = &sqliteSessionStore{db: db.write}
	a.sm = scs.New()
	a.sm.Store = a.store
	a.sm.Lifetime = 30 * 24 * time.Hour
	a.sm.Cookie.Name = "questlog_session"
	a.sm.Cookie.Path = "/"
	a.sm.Cookie.HttpOnly = true
	a.sm.Cookie.Persist = true
	a.sm.Cookie.SameSite = http.SameSiteLaxMode
	// SCS's Secure flag is global; leave it off here and add "; Secure" per
	// response in sessionCookies when the request actually arrived over HTTPS.
	a.sm.Cookie.Secure = false
	a.limiter = newLoginLimiter(15*time.Minute, 5, 50)

	a.templates = map[string]*template.Template{}
	pages := []string{"login", "register", "logout", "board", "projects", "project", "tasks", "task_form", "schedule", "subjects", "subject", "settings", "appearance", "error"}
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
	for _, origin := range a.publicOrigins {
		_ = cop.AddTrustedOrigin(origin)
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
	// sessionCookies must wrap LoadAndSave from the outside: SCS writes the
	// Set-Cookie header into the ResponseWriter it was given.
	h = a.sessionCookies(h)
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
	mux.HandleFunc("GET /settings/appearance", a.handleAppearance)
	mux.HandleFunc("POST /settings/appearance", a.handleAppearancePost)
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
	proto := r.Header.Get("X-Forwarded-Proto")
	if i := strings.IndexByte(proto, ','); i >= 0 {
		proto = proto[:i]
	}
	if strings.EqualFold(strings.TrimSpace(proto), "https") {
		return true
	}
	return a.publicHosts[hostKey(r.Host)]
}

func (a *App) cookieSecure(r *http.Request) bool {
	if a.secureOverride != nil {
		return *a.secureOverride
	}
	return a.requestIsHTTPS(r)
}

// secureCookieWriter appends "; Secure" to Set-Cookie headers on responses to
// HTTPS requests, before the headers are flushed.
type secureCookieWriter struct {
	http.ResponseWriter
	secure      bool
	wroteHeader bool
}

func withSecureAttr(cookie string) string {
	for _, part := range strings.Split(cookie, ";") {
		if strings.EqualFold(strings.TrimSpace(part), "secure") {
			return cookie
		}
	}
	return cookie + "; Secure"
}

func (w *secureCookieWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.wroteHeader = true
		if w.secure {
			h := w.ResponseWriter.Header()
			if cookies := h.Values("Set-Cookie"); len(cookies) > 0 {
				h.Del("Set-Cookie")
				for _, c := range cookies {
					h.Add("Set-Cookie", withSecureAttr(c))
				}
			}
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *secureCookieWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

func (w *secureCookieWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// sessionCookies marks session cookies Secure per request so the same
// deployment works over local HTTP and HTTPS (Funnel/reverse proxy).
func (a *App) sessionCookies(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&secureCookieWriter{ResponseWriter: w, secure: a.cookieSecure(r)}, r)
	})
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
	ThemeCSS     template.CSS
	ThemeMode    string
	ThemeColor   string
	Theme        Theme
	ThemeName    string
}

func themeDisplayName(t Theme) string {
	if p, ok := themePresetByID(t.Preset); ok {
		return p.Name
	}
	return "Custom"
}

func (a *App) base(r *http.Request, title, nav string) Base {
	u := currentUser(r)
	built := themeForUser(u)
	b := Base{
		Title:      title,
		Nav:        nav,
		User:       u,
		ThemeCSS:   template.CSS(built.CSS),
		ThemeMode:  built.Mode,
		ThemeColor: built.Tokens["bg"],
		Theme:      built.Theme,
		ThemeName:  themeDisplayName(built.Theme),
	}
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
