package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestThemeEngineMatchesTrackpocket(t *testing.T) {
	if len(ThemePresets) != 6 {
		t.Fatalf("presets = %d, want 6", len(ThemePresets))
	}
	wantPresets := []struct{ id, name, main, accent, action string }{
		{"emerald", "Emerald Ledger", "#1b1e1d", "#10b981", "#f59e0b"},
		{"cobalt", "Midnight Cobalt", "#141a24", "#4f8cff", "#f2b84b"},
		{"oxblood", "Oxblood Brass", "#201716", "#e07a5f", "#e9b44c"},
		{"forest", "Forest Clay", "#18201a", "#7cb342", "#d9a05b"},
		{"graphite", "Graphite Lime", "#161716", "#a3e635", "#facc15"},
		{"parchment", "Parchment Teal", "#f2ede3", "#0f766e", "#c2410c"},
	}
	for i, w := range wantPresets {
		p := ThemePresets[i]
		if p.ID != w.id || p.Name != w.name || p.Main != w.main || p.Accent != w.accent || p.Action != w.action {
			t.Fatalf("preset %d = %+v, want %+v", i, p, w)
		}
	}

	built := buildTheme(DefaultTheme)
	if built.Mode != "dark" {
		t.Fatalf("default mode = %s", built.Mode)
	}
	if built.Tokens["bg"] != "#1b1e1d" || built.Tokens["accent"] != "#10b981" || built.Tokens["action"] != "#f59e0b" {
		t.Fatalf("default base colours = %v", built.Tokens)
	}
	// Exact derived tokens from Trackpocket's shared/theme.js for Emerald Ledger.
	wantTokens := map[string]string{
		"surface":     "#252827",
		"surface-2":   "#2c2f2e",
		"surface-3":   "#343736",
		"text":        "#f1f2f1",
		"muted":       "#868887",
		"faint":       "#626463",
		"line":        "#333635",
		"line-strong": "#424443",
		"accent-soft": "#19342b",
		"accent-dim":  "#165f47",
		"action-soft": "#3a301a",
		"action-dim":  "#775415",
		"danger":      "#f87171",
		"danger-soft": "#3c2a2a",
		"shadow":      "rgba(0, 0, 0, 0.42)",
	}
	for k, want := range wantTokens {
		if got := built.Tokens[k]; got != want {
			t.Errorf("default token %s = %q, want %q", k, got, want)
		}
	}
	if themeContrastRatio(built.Tokens["bg"], built.Tokens["text"]) < 10 {
		t.Errorf("default text contrast too low: %v", themeContrastRatio(built.Tokens["bg"], built.Tokens["text"]))
	}
	if themeContrastRatio(built.Tokens["bg"], built.Tokens["accent-ink"]) < 4.5 {
		t.Errorf("accent-ink contrast = %v", themeContrastRatio(built.Tokens["bg"], built.Tokens["accent-ink"]))
	}
	if themeContrastRatio(built.Tokens["bg"], built.Tokens["action-ink"]) < 3.2 {
		t.Errorf("action-ink contrast = %v", themeContrastRatio(built.Tokens["bg"], built.Tokens["action-ink"]))
	}
	if len(built.Warnings) != 0 {
		t.Errorf("default theme warnings = %v", built.Warnings)
	}
	if !strings.HasPrefix(built.CSS, ":root{--bg:#1b1e1d;--surface:#252827;") || !strings.HasSuffix(built.CSS, ";color-scheme:dark}") {
		t.Errorf("default CSS = %q", built.CSS)
	}
	for _, key := range themeTokenOrder {
		if _, ok := built.Tokens[key]; !ok {
			t.Errorf("token %s missing", key)
		}
		if !strings.Contains(built.CSS, "--"+key+":") {
			t.Errorf("CSS missing variable --%s", key)
		}
	}

	// Light theme support (Parchment Teal).
	parchment, _ := themePresetByID("parchment")
	light := buildTheme(Theme{Preset: parchment.ID, Main: parchment.Main, Accent: parchment.Accent, Action: parchment.Action})
	if light.Mode != "light" || !strings.HasSuffix(light.CSS, "color-scheme:light}") {
		t.Fatalf("parchment mode = %s css tail = %s", light.Mode, light.CSS[len(light.CSS)-30:])
	}
	if light.Tokens["danger"] != "#b42318" || light.Tokens["shadow"] != "rgba(41, 37, 30, 0.14)" {
		t.Fatalf("light danger/shadow = %s / %s", light.Tokens["danger"], light.Tokens["shadow"])
	}
	if themeLuminance(light.Tokens["text"]) >= themeLuminance(light.Tokens["bg"]) {
		t.Fatalf("light theme text should be darker than background")
	}

	// Warnings for colours that are too close together.
	low := buildTheme(Theme{Preset: "custom", Main: "#101010", Accent: "#111111", Action: "#121212"})
	if len(low.Warnings) != 2 {
		t.Fatalf("low-contrast warnings = %v, want 2", low.Warnings)
	}
}

func TestThemeParsingAndInputValidation(t *testing.T) {
	if got := parseTheme(""); got != DefaultTheme {
		t.Fatalf("parseTheme empty = %+v", got)
	}
	if got := parseTheme("not json"); got != DefaultTheme {
		t.Fatalf("parseTheme invalid = %+v", got)
	}
	// Preset-only JSON fills in the preset's colours.
	got := parseTheme(`{"preset":"cobalt"}`)
	if got.Preset != "cobalt" || got.Main != "#141a24" || got.Accent != "#4f8cff" || got.Action != "#f2b84b" {
		t.Fatalf("parseTheme cobalt = %+v", got)
	}
	// Unknown preset becomes custom with fallbacks.
	got = parseTheme(`{"preset":"neon","main":"#112233"}`)
	if got.Preset != "custom" || got.Main != "#112233" || got.Accent != DefaultTheme.Accent || got.Action != DefaultTheme.Action {
		t.Fatalf("parseTheme unknown = %+v", got)
	}
	got = parseTheme(`{"preset":"custom","main":"#abc","accent":"#DEF","action":"112233"}`)
	if got.Main != "#aabbcc" || got.Accent != "#ddeeff" || got.Action != "#112233" {
		t.Fatalf("parseTheme shorthand = %+v", got)
	}

	picked, err := themeFromInput("graphite", "", "", "")
	if err != nil || picked.Preset != "graphite" || picked.Main != "#161716" || picked.Accent != "#a3e635" || picked.Action != "#facc15" {
		t.Fatalf("themeFromInput preset = %+v %v", picked, err)
	}
	if _, err := themeFromInput("neon", "", "", ""); err == nil {
		t.Fatal("unknown preset accepted")
	}
	custom, err := themeFromInput("custom", "#112233", "#445566", "#778899")
	if err != nil || custom.Preset != "custom" || custom.Main != "#112233" || custom.Accent != "#445566" || custom.Action != "#778899" {
		t.Fatalf("themeFromInput custom = %+v %v", custom, err)
	}
	if _, err := themeFromInput("", "", "", ""); err == nil {
		t.Fatal("empty custom colours accepted")
	}
	if _, err := themeFromInput("custom", "#112233", "red", "#778899"); err == nil {
		t.Fatal("named colour accepted")
	}

	for _, bad := range []string{"", "red", "#12", "#12345", "#gggggg", "#123456;}", "<script>"} {
		if c := normalizeHex(bad); c != "" {
			t.Errorf("normalizeHex(%q) = %q, want empty", bad, c)
		}
	}
	for in, want := range map[string]string{"#ABC": "#aabbcc", "a1b2c3": "#a1b2c3", " #F59E0B ": "#f59e0b"} {
		if c := normalizeHex(in); c != want {
			t.Errorf("normalizeHex(%q) = %q, want %q", in, c, want)
		}
	}
}

func TestAppearancePageAndThemePersistence(t *testing.T) {
	e := newTestEnv(t)
	client := e.registerAndLogin("themuser", "Asia/Manila")
	u := e.userByName("themuser")

	// Default theme renders on authenticated and anonymous pages.
	resp, body := e.get(client, "/")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, `<style id="theme-vars">:root{--bg:#1b1e1d;--surface:#252827;`)
	mustContain(t, body, `name="theme-color" content="#1b1e1d"`)
	mustContain(t, body, `name="color-scheme" content="dark"`)
	mustContain(t, body, "brand-mark")
	mustNotContain(t, body, "ZgotmplZ")

	resp, body = e.getAnon("/login")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, `<style id="theme-vars">:root{--bg:#1b1e1d;`)
	mustContain(t, body, "eyebrow-dot")
	mustContain(t, body, "auth-swatches")

	// Settings links to appearance and shows current preset name + dots.
	resp, body = e.get(client, "/settings")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, `href="/settings/appearance"`)
	mustContain(t, body, "Emerald Ledger")
	mustContain(t, body, "theme-dots")

	// Appearance page shows all presets, custom colours and live preview.
	resp, body = e.get(client, "/settings/appearance")
	mustStatus(t, resp, http.StatusOK, body)
	for _, want := range []string{
		"Emerald Ledger", "Midnight Cobalt", "Oxblood Brass", "Forest Clay", "Graphite Lime", "Parchment Teal",
		"Custom", "data-theme-form", "data-theme-preview", "data-color-main", "data-color-accent", "data-color-action",
		`name="preset" value="emerald"`, "data-main=\"#1b1e1d\"", "Live preview", "60 / 30 / 10",
	} {
		mustContain(t, body, want)
	}
	mustNotContain(t, body, "ZgotmplZ")
	mustContain(t, body, `name="preset" value="emerald" data-main="#1b1e1d" data-accent="#10b981" data-action="#f59e0b" checked`)

	// Save a preset.
	resp, body = e.postForm(client, "/settings/appearance", url.Values{"preset": {"oxblood"}, "main": {"#1b1e1d"}, "accent": {"#10b981"}, "action": {"#f59e0b"}})
	mustStatus(t, resp, http.StatusOK, body)
	if resp.Request.URL.Path != "/settings/appearance" {
		t.Fatalf("save theme landed on %s", resp.Request.URL.Path)
	}
	mustContain(t, body, "Theme saved.")
	mustContain(t, body, `<style id="theme-vars">:root{--bg:#201716;`)
	mustContain(t, body, "--accent:#e07a5f")
	mustContain(t, body, "--action:#e9b44c")
	mustContain(t, body, `name="preset" value="oxblood" data-main="#201716" data-accent="#e07a5f" data-action="#e9b44c" checked`)
	u = e.userByName("themuser")
	if parsed := parseTheme(u.Theme); parsed.Preset != "oxblood" || parsed.Main != "#201716" {
		t.Fatalf("stored theme = %q (parsed %+v)", u.Theme, parsed)
	}

	// The chosen theme applies across the app, including meta theme-color.
	resp, body = e.get(client, "/tasks")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, `<style id="theme-vars">:root{--bg:#201716;`)
	mustContain(t, body, `name="theme-color" content="#201716"`)

	// Save a custom theme (light mode check via colour values).
	resp, body = e.postForm(client, "/settings/appearance", url.Values{"preset": {"custom"}, "main": {"#f2ede3"}, "accent": {"#0f766e"}, "action": {"#c2410c"}})
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, `<style id="theme-vars">:root{--bg:#f2ede3;`)
	mustContain(t, body, ";color-scheme:light}")
	mustContain(t, body, `name="color-scheme" content="light"`)
	mustContain(t, body, `name="preset" value="custom" data-custom-preset checked`)

	// Invalid inputs return 400 and leave the saved theme untouched.
	resp, body = e.postForm(client, "/settings/appearance", url.Values{"preset": {"neon"}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "does not exist")
	savedBefore := e.userByName("themuser").Theme
	resp, body = e.postForm(client, "/settings/appearance", url.Values{"preset": {"custom"}, "main": {"#112233"}, "accent": {"nope"}, "action": {"#778899"}})
	mustStatus(t, resp, http.StatusBadRequest, body)
	mustContain(t, body, "Pick all three theme colours.")
	if after := e.userByName("themuser").Theme; after != savedBefore {
		t.Fatalf("invalid theme save changed stored theme: %q -> %q", savedBefore, after)
	}
	mustContain(t, body, `<style id="theme-vars">:root{--bg:#f2ede3;`) // page still uses saved theme

	// Another user keeps their own (default) theme.
	other := e.registerAndLogin("otherthemuser", "Asia/Manila")
	resp, body = e.get(other, "/")
	mustStatus(t, resp, http.StatusOK, body)
	mustContain(t, body, `<style id="theme-vars">:root{--bg:#1b1e1d;`)

	// JSON export includes the user's theme.
	resp, body = e.get(client, "/settings/export.json")
	mustStatus(t, resp, http.StatusOK, body)
	backup := decodeBody[exportBackup](t, body)
	if backup.User.Theme.Preset != "custom" || backup.User.Theme.Main != "#f2ede3" || backup.User.Theme.Accent != "#0f766e" || backup.User.Theme.Action != "#c2410c" {
		t.Fatalf("exported theme = %+v", backup.User.Theme)
	}
	_ = u

	// Migration 0002 is recorded.
	var mig int
	if err := e.db.read.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE name = '0002_user_theme.sql'`).Scan(&mig); err != nil || mig != 1 {
		t.Fatalf("0002 migration count = %d, %v", mig, err)
	}
}
