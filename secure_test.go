package main

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestRequestIsHTTPSAndOriginParsing(t *testing.T) {
	if _, _, _, ok := parseOrigin(""); ok {
		t.Fatal("empty origin accepted")
	}
	for _, bad := range []string{"not a url", "ftp://example.com", "https://", "https://<your-funnel-hostname>", "https://your-real-funnel-host.ts.net"} {
		_, _, _, ok := parseOrigin(bad)
		if bad == "https://your-real-funnel-host.ts.net" {
			if !ok {
				t.Fatalf("%q should be syntactically valid", bad)
			}
			continue
		}
		if ok {
			t.Fatalf("bad origin %q accepted", bad)
		}
	}
	origin, host, https, ok := parseOrigin("https://Funnel.Example.TS.NET:443/")
	if !ok || !https || host != "funnel.example.ts.net" || origin != "https://funnel.example.ts.net" {
		t.Fatalf("parseOrigin = %q %q %v %v", origin, host, https, ok)
	}
	if origin, host, https, ok := parseOrigin("http://homedroid:4321/"); !ok || https || host != "homedroid:4321" || origin != "http://homedroid:4321" {
		t.Fatalf("local origin parse = %q %q %v %v", origin, host, https, ok)
	}

	e := newTestEnvWithConfig(t, Config{
		PublicURL:     "https://funnel.example.ts.net",
		BaseURL:       "http://homedroid:4321",
		ArgonMemoryKB: 8 * 1024,
		ArgonIters:    1,
	})
	cases := []struct {
		name    string
		makeReq func() *http.Request
		want    bool
	}{
		{"plain local host", func() *http.Request { return httptest.NewRequest("GET", "http://homedroid:4321/login", nil) }, false},
		{"localhost", func() *http.Request { return httptest.NewRequest("GET", "http://localhost:4321/login", nil) }, false},
		{"lan ip", func() *http.Request { return httptest.NewRequest("GET", "http://192.168.1.4:4321/login", nil) }, false},
		{"direct tls", func() *http.Request {
			r := httptest.NewRequest("GET", "http://questlog.local/login", nil)
			r.TLS = &tls.ConnectionState{}
			return r
		}, true},
		{"forwarded https", func() *http.Request {
			r := httptest.NewRequest("GET", "http://homedroid:4321/login", nil)
			r.Header.Set("X-Forwarded-Proto", "https")
			return r
		}, true},
		{"forwarded proto list", func() *http.Request {
			r := httptest.NewRequest("GET", "http://homedroid:4321/login", nil)
			r.Header.Set("X-Forwarded-Proto", "HTTPS, http")
			return r
		}, true},
		{"forwarded http", func() *http.Request {
			r := httptest.NewRequest("GET", "http://homedroid:4321/login", nil)
			r.Header.Set("X-Forwarded-Proto", "http")
			return r
		}, false},
		{"public host match", func() *http.Request {
			r := httptest.NewRequest("GET", "http://funnel.example.ts.net/login", nil)
			return r
		}, true},
		{"public host match default port", func() *http.Request {
			r := httptest.NewRequest("GET", "http://funnel.example.ts.net/login", nil)
			r.Host = "FUNNEL.EXAMPLE.TS.NET:443"
			return r
		}, true},
		{"http base url host is not forced https", func() *http.Request {
			r := httptest.NewRequest("GET", "http://homedroid:4321/login", nil)
			return r
		}, false},
	}
	for _, tc := range cases {
		if got := e.app.requestIsHTTPS(tc.makeReq()); got != tc.want {
			t.Errorf("%s: requestIsHTTPS = %v, want %v", tc.name, got, tc.want)
		}
	}

	// A syntactically invalid placeholder must not crash startup or mark local HTTP as HTTPS.
	bad := newTestEnvWithConfig(t, Config{BaseURL: "https://<your-funnel-hostname>", ArgonMemoryKB: 8 * 1024, ArgonIters: 1})
	if len(bad.app.publicHosts) != 0 || len(bad.app.publicOrigins) != 0 {
		t.Fatalf("invalid placeholder registered origins: %v %v", bad.app.publicHosts, bad.app.publicOrigins)
	}
	if bad.app.requestIsHTTPS(httptest.NewRequest("GET", "http://homedroid:4321/login", nil)) {
		t.Fatal("invalid placeholder should not mark local HTTP as HTTPS")
	}
}

func TestLocalHTTPLoginWorksWithPublicURLConfigured(t *testing.T) {
	// Regression: a fake/real https PUBLIC_URL or legacy BASE_URL must not stop
	// local HTTP logins on http://homedroid:4321 (or localhost / phone IP).
	configs := []Config{
		{PublicURL: "https://funnel.example.ts.net"},
		{BaseURL: "https://your-real-funnel-host.ts.net"},
		{PublicURL: "https://funnel.example.ts.net", BaseURL: "http://homedroid:4321"},
	}
	for i, cfg := range configs {
		cfg.ArgonMemoryKB = 8 * 1024
		cfg.ArgonIters = 1
		e := newTestEnvWithConfig(t, cfg)
		client := e.registerAndLogin("localuser"+itoa(i), "Asia/Manila")
		resp, body := e.get(client, "/")
		mustStatus(t, resp, http.StatusOK, body)
		if resp.Request.URL.Path != "/" {
			t.Fatalf("config %d: local login landed on %s, want /", i, resp.Request.URL.Path)
		}
		mustContain(t, body, "Quest Board")
		resp, _ = e.getAnon("/login")
		if hsts := resp.Header.Get("Strict-Transport-Security"); hsts != "" {
			t.Fatalf("config %d: plain HTTP response sent HSTS %q", i, hsts)
		}
	}
}

func TestSecureCookiePerRequestHostMatchAndWriter(t *testing.T) {
	e := newTestEnvWithConfig(t, Config{PublicURL: "https://funnel.example.ts.net", ArgonMemoryKB: 8 * 1024, ArgonIters: 1})
	e.seedUser("hostuser", "Asia/Manila", false)
	h := e.app.Handler()

	// Request arriving with the PUBLIC_URL Host is treated as HTTPS even without
	// an X-Forwarded-Proto header.
	form := url.Values{"username": {"hostuser"}, "password": {"password123"}}.Encode()
	req := httptest.NewRequest(http.MethodPost, "http://funnel.example.ts.net/login", strings.NewReader(form))
	req.Host = "funnel.example.ts.net"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("host-match login status = %d, want 303", rr.Code)
	}
	if hsts := rr.Header().Get("Strict-Transport-Security"); hsts == "" {
		t.Fatal("host-match response missing HSTS")
	}
	ck := findSessionCookie(rr.Result())
	if ck == nil || !ck.Secure {
		t.Fatalf("host-match login cookie = %+v, want Secure", ck)
	}

	// GET /healthz over host match also gets HSTS.
	req = httptest.NewRequest(http.MethodGet, "http://funnel.example.ts.net/healthz", nil)
	req.Host = "funnel.example.ts.net"
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || rr.Header().Get("Strict-Transport-Security") == "" {
		t.Fatalf("host-match healthz: %d HSTS=%q", rr.Code, rr.Header().Get("Strict-Transport-Security"))
	}

	// Writer unit checks: appends once, never duplicates, leaves non-secure alone.
	rr = httptest.NewRecorder()
	rr.Header().Add("Set-Cookie", "questlog_session=abc; Path=/; HttpOnly; SameSite=Lax")
	rr.Header().Add("Set-Cookie", "other=1; Path=/; Secure; HttpOnly")
	w := &secureCookieWriter{ResponseWriter: rr, secure: true}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
	cookies := rr.Result().Cookies()
	if len(cookies) != 2 {
		t.Fatalf("cookies = %d, want 2", len(cookies))
	}
	if !cookies[0].Secure {
		t.Fatalf("first cookie not Secure: %+v", cookies[0])
	}
	if !cookies[1].Secure {
		t.Fatalf("second cookie lost Secure: %+v", cookies[1])
	}
	if strings.Count(strings.ToLower(rr.Header().Values("Set-Cookie")[1]), "secure") != 1 {
		t.Fatalf("Secure attribute duplicated: %q", rr.Header().Values("Set-Cookie")[1])
	}
	rr2 := httptest.NewRecorder()
	rr2.Header().Add("Set-Cookie", "questlog_session=abc; Path=/; HttpOnly; SameSite=Lax")
	w2 := &secureCookieWriter{ResponseWriter: rr2, secure: false}
	w2.WriteHeader(http.StatusOK)
	if c := rr2.Result().Cookies()[0]; c.Secure {
		t.Fatalf("non-secure writer marked cookie Secure: %+v", c)
	}
}

func TestSecureCookieOverride(t *testing.T) {
	// SECURE_COOKIES=false keeps cookies non-Secure even behind a forwarding HTTPS proxy.
	eFalse := newTestEnvWithConfig(t, Config{PublicURL: "https://funnel.example.ts.net", SecureCookies: ptrBool(false), ArgonMemoryKB: 8 * 1024, ArgonIters: 1})
	eFalse.seedUser("overrideuser", "Asia/Manila", false)
	c := eFalse.newClient()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, body := eFalse.request(c, http.MethodPost, "/login", strings.NewReader(url.Values{"username": {"overrideuser"}, "password": {"password123"}}.Encode()),
		"application/x-www-form-urlencoded", map[string]string{"X-Forwarded-Proto": "https"})
	mustStatus(t, resp, http.StatusSeeOther, body)
	if ck := findSessionCookie(resp); ck == nil || ck.Secure {
		t.Fatalf("SECURE_COOKIES=false cookie = %+v, want non-Secure", ck)
	}

	// SECURE_COOKIES=true forces Secure even on plain HTTP.
	eTrue := newTestEnvWithConfig(t, Config{SecureCookies: ptrBool(true), ArgonMemoryKB: 8 * 1024, ArgonIters: 1})
	eTrue.seedUser("overrideuser", "Asia/Manila", false)
	c2 := eTrue.newClient()
	c2.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, body = eTrue.postForm(c2, "/login", url.Values{"username": {"overrideuser"}, "password": {"password123"}})
	mustStatus(t, resp, http.StatusSeeOther, body)
	if ck := findSessionCookie(resp); ck == nil || !ck.Secure {
		t.Fatalf("SECURE_COOKIES=true cookie = %+v, want Secure", ck)
	}
	if hsts := resp.Header.Get("Strict-Transport-Security"); hsts != "" {
		t.Fatalf("plain HTTP request should not send HSTS even with SECURE_COOKIES=true, got %q", hsts)
	}
}
