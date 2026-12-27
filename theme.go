package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Theme is Trackpocket's three-colour theme model: main (~60% of the screen),
// accent (~30%), and action (~10%, primary calls to action). Everything else
// is derived for readability by buildTheme.
type Theme struct {
	Preset string `json:"preset"`
	Main   string `json:"main"`
	Accent string `json:"accent"`
	Action string `json:"action"`
}

type ThemePreset struct {
	ID      string
	Name    string
	Tagline string
	Main    string
	Accent  string
	Action  string
}

// ThemePresets mirrors Trackpocket's presets exactly.
var ThemePresets = []ThemePreset{
	{"emerald", "Emerald Ledger", "Graphite, emerald, amber", "#1b1e1d", "#10b981", "#f59e0b"},
	{"cobalt", "Midnight Cobalt", "Ink, electric blue, gold", "#141a24", "#4f8cff", "#f2b84b"},
	{"oxblood", "Oxblood Brass", "Wine, clay, brass", "#201716", "#e07a5f", "#e9b44c"},
	{"forest", "Forest Clay", "Pine, moss, warm clay", "#18201a", "#7cb342", "#d9a05b"},
	{"graphite", "Graphite Lime", "Near-black, lime, yellow", "#161716", "#a3e635", "#facc15"},
	{"parchment", "Parchment Teal", "Paper, teal, burnt orange", "#f2ede3", "#0f766e", "#c2410c"},
}

var DefaultTheme = Theme{Preset: "emerald", Main: "#1b1e1d", Accent: "#10b981", Action: "#f59e0b"}

var themeTokenOrder = []string{
	"bg", "surface", "surface-2", "surface-3", "text", "muted", "faint", "line", "line-strong",
	"accent", "accent-ink", "accent-soft", "accent-dim", "on-accent",
	"action", "action-ink", "action-soft", "action-dim", "on-action",
	"danger", "danger-soft", "shadow",
}

type BuiltTheme struct {
	Theme
	Mode     string
	Tokens   map[string]string
	CSS      string
	Warnings []string
}

var defaultBuiltTheme = buildTheme(DefaultTheme)

var hexColorRe = regexp.MustCompile(`^#[0-9a-f]{6}$`)

func normalizeHex(value string) string {
	v := strings.TrimSpace(value)
	if v == "" || strings.ContainsAny(v, "<>\"'\\ \t\r\n;{}") {
		return ""
	}
	if !strings.HasPrefix(v, "#") {
		v = "#" + v
	}
	if len(v) == 4 && v[0] == '#' {
		v = "#" + string([]byte{v[1], v[1], v[2], v[2], v[3], v[3]})
	}
	v = strings.ToLower(v)
	if !hexColorRe.MatchString(v) {
		return ""
	}
	return v
}

func themePresetByID(id string) (ThemePreset, bool) {
	for _, p := range ThemePresets {
		if p.ID == id {
			return p, true
		}
	}
	return ThemePreset{}, false
}

func parseTheme(raw string) Theme {
	var t Theme
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &t); err != nil {
			return DefaultTheme
		}
	} else {
		return DefaultTheme
	}
	preset := t.Preset
	if preset == "" {
		preset = "custom"
	}
	p, fromPreset := themePresetByID(preset)
	if preset == "custom" {
		fromPreset = false
	}
	result := Theme{Preset: "custom"}
	if fromPreset {
		result.Preset = p.ID
	}
	pick := func(value, presetValue, fallback string) string {
		if c := normalizeHex(value); c != "" {
			return c
		}
		if fromPreset {
			return presetValue
		}
		return fallback
	}
	presetMain, presetAccent, presetAction := "", "", ""
	if fromPreset {
		presetMain, presetAccent, presetAction = p.Main, p.Accent, p.Action
	}
	result.Main = pick(t.Main, presetMain, DefaultTheme.Main)
	result.Accent = pick(t.Accent, presetAccent, DefaultTheme.Accent)
	result.Action = pick(t.Action, presetAction, DefaultTheme.Action)
	return result
}

func themeFromInput(preset, main, accent, action string) (Theme, error) {
	preset = strings.TrimSpace(preset)
	if preset != "" && preset != "custom" {
		p, ok := themePresetByID(preset)
		if !ok {
			return Theme{}, errors.New("That theme preset does not exist.")
		}
		return Theme{Preset: p.ID, Main: p.Main, Accent: p.Accent, Action: p.Action}, nil
	}
	colors := []string{normalizeHex(main), normalizeHex(accent), normalizeHex(action)}
	for _, c := range colors {
		if c == "" {
			return Theme{}, errors.New("Pick all three theme colours.")
		}
	}
	return Theme{Preset: "custom", Main: colors[0], Accent: colors[1], Action: colors[2]}, nil
}

func hexToRGB(hex string) (int, int, int) {
	v := normalizeHex(hex)
	if v == "" {
		v = "#000000"
	}
	r, _ := strconv.ParseInt(v[1:3], 16, 32)
	g, _ := strconv.ParseInt(v[3:5], 16, 32)
	b, _ := strconv.ParseInt(v[5:7], 16, 32)
	return int(r), int(g), int(b)
}

func clamp255(n float64) int {
	if n < 0 {
		return 0
	}
	if n > 255 {
		return 255
	}
	return int(math.Round(n))
}

// mixColors blends two hex colours; amount 0 returns a, amount 1 returns b.
func mixColors(a, b string, amount float64) string {
	t := math.Max(0, math.Min(1, amount))
	ar, ag, ab := hexToRGB(a)
	br, bg, bb := hexToRGB(b)
	r := clamp255(float64(ar) + float64(br-ar)*t)
	g := clamp255(float64(ag) + float64(bg-ag)*t)
	bl := clamp255(float64(ab) + float64(bb-ab)*t)
	return fmt.Sprintf("#%02x%02x%02x", r, g, bl)
}

func themeChannel(v int) float64 {
	c := float64(v) / 255.0
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func themeLuminance(hex string) float64 {
	r, g, b := hexToRGB(hex)
	return 0.2126*themeChannel(r) + 0.7152*themeChannel(g) + 0.0722*themeChannel(b)
}

func themeContrastRatio(a, b string) float64 {
	la, lb := themeLuminance(a), themeLuminance(b)
	light, dark := math.Max(la, lb), math.Min(la, lb)
	return (light + 0.05) / (dark + 0.05)
}

func themeReadableOn(background string) string {
	light, dark := "#f7faf8", "#0b0f0d"
	if themeContrastRatio(background, light) >= themeContrastRatio(background, dark) {
		return light
	}
	return dark
}

func themeEnsureContrast(foreground, background string, target float64) string {
	color := normalizeHex(foreground)
	bg := normalizeHex(background)
	if color == "" || bg == "" {
		return foreground
	}
	if themeContrastRatio(color, bg) >= target {
		return color
	}
	direction := themeReadableOn(bg)
	for step := 1; step <= 20; step++ {
		color = mixColors(foreground, direction, float64(step)/20.0)
		if themeContrastRatio(color, bg) >= target {
			return color
		}
	}
	return direction
}

func themeWarnings(theme Theme) []string {
	var warnings []string
	if themeContrastRatio(theme.Main, theme.Accent) < 2.2 {
		warnings = append(warnings, "The accent is very close to the main colour, so highlights may be hard to see.")
	}
	if themeContrastRatio(theme.Main, theme.Action) < 2.2 {
		warnings = append(warnings, "The call-to-action colour is very close to the main colour.")
	}
	return warnings
}

// buildTheme derives all CSS tokens from a three-colour theme, matching
// Trackpocket's shared/theme.js derivation rules.
func buildTheme(theme Theme) BuiltTheme {
	main, accent, action := theme.Main, theme.Accent, theme.Action
	light := themeLuminance(main) > 0.42
	direction := "#ffffff"
	if light {
		direction = "#101312"
	}
	f := func(lightV, darkV float64) float64 {
		if light {
			return lightV
		}
		return darkV
	}

	text := mixColors(direction, main, f(0.08, 0.06))
	surface := mixColors(main, direction, f(0.035, 0.045))
	surface2 := mixColors(main, direction, f(0.065, 0.075))
	surface3 := mixColors(main, direction, f(0.1, 0.11))
	muted := mixColors(text, main, 0.5)
	faint := mixColors(text, main, 0.67)
	line := mixColors(main, direction, f(0.1, 0.105))
	lineStrong := mixColors(main, direction, f(0.16, 0.17))

	accentInk := themeEnsureContrast(accent, main, 4.5)
	actionInk := themeEnsureContrast(action, main, 3.2)
	accentSoft := mixColors(accent, main, f(0.88, 0.86))
	accentDim := mixColors(accent, main, 0.58)
	actionSoft := mixColors(action, main, f(0.88, 0.86))
	actionDim := mixColors(action, main, 0.58)
	danger := "#f87171"
	dangerSoft := mixColors(danger, main, 0.85)
	shadow := "rgba(0, 0, 0, 0.42)"
	mode := "dark"
	if light {
		danger = "#b42318"
		dangerSoft = mixColors(danger, main, 0.88)
		shadow = "rgba(41, 37, 30, 0.14)"
		mode = "light"
	}

	tokens := map[string]string{
		"bg":          main,
		"surface":     surface,
		"surface-2":   surface2,
		"surface-3":   surface3,
		"text":        text,
		"muted":       muted,
		"faint":       faint,
		"line":        line,
		"line-strong": lineStrong,
		"accent":      accent,
		"accent-ink":  accentInk,
		"accent-soft": accentSoft,
		"accent-dim":  accentDim,
		"on-accent":   themeReadableOn(accent),
		"action":      action,
		"action-ink":  actionInk,
		"action-soft": actionSoft,
		"action-dim":  actionDim,
		"on-action":   themeReadableOn(action),
		"danger":      danger,
		"danger-soft": dangerSoft,
		"shadow":      shadow,
	}

	parts := make([]string, 0, len(themeTokenOrder))
	for _, key := range themeTokenOrder {
		parts = append(parts, "--"+key+":"+tokens[key])
	}
	css := ":root{" + strings.Join(parts, ";") + ";color-scheme:" + mode + "}"

	return BuiltTheme{
		Theme:    theme,
		Mode:     mode,
		Tokens:   tokens,
		CSS:      css,
		Warnings: themeWarnings(theme),
	}
}

// themeForUser returns the stored theme for a user, or the default Emerald
// Ledger theme for anonymous visitors / users who never picked one.
func themeForUser(u *User) BuiltTheme {
	if u == nil || strings.TrimSpace(u.Theme) == "" {
		return defaultBuiltTheme
	}
	return buildTheme(parseTheme(u.Theme))
}
