package main

import (
	"encoding/json"
	"net/http"
)

type AppearancePage struct {
	Base
	Presets  []ThemePreset
	Preset   string
	Main     string
	Accent   string
	Action   string
	Mode     string
	Warnings []string
	Notice   string
	Error    string
}

func (a *App) appearancePageData(r *http.Request, msg string) AppearancePage {
	u := currentUser(r)
	built := themeForUser(u)
	page := AppearancePage{
		Base:     a.base(r, "Appearance", "settings"),
		Presets:  ThemePresets,
		Preset:   built.Preset,
		Main:     built.Main,
		Accent:   built.Accent,
		Action:   built.Action,
		Mode:     built.Mode,
		Warnings: built.Warnings,
		Error:    msg,
	}
	if r.URL.Query().Get("ok") == "theme" {
		page.Notice = "Theme saved."
	}
	return page
}

func (a *App) handleAppearance(w http.ResponseWriter, r *http.Request) {
	a.renderPage(w, r, "appearance", a.appearancePageData(r, ""))
}

func (a *App) handleAppearancePost(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	rawPreset := r.FormValue("preset")
	rawMain := r.FormValue("main")
	rawAccent := r.FormValue("accent")
	rawAction := r.FormValue("action")

	theme, err := themeFromInput(rawPreset, rawMain, rawAccent, rawAction)
	if err != nil {
		page := a.appearancePageData(r, err.Error())
		page.Notice = ""
		// Keep the submitted form values visible so the user can fix them.
		if p, ok := themePresetByID(rawPreset); ok {
			page.Preset = p.ID
			page.Main, page.Accent, page.Action = p.Main, p.Accent, p.Action
		} else {
			page.Preset = "custom"
			if c := normalizeHex(rawMain); c != "" {
				page.Main = c
			}
			if c := normalizeHex(rawAccent); c != "" {
				page.Accent = c
			}
			if c := normalizeHex(rawAction); c != "" {
				page.Action = c
			}
		}
		a.renderStatus(w, r, http.StatusBadRequest, "appearance", page)
		return
	}

	data, err := json.Marshal(theme)
	if err != nil {
		a.logger.Printf("marshal theme: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not save the theme.")
		return
	}
	if err := updateUserTheme(a.db, u.ID, string(data)); err != nil {
		a.logger.Printf("update theme: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not save the theme.")
		return
	}
	http.Redirect(w, r, "/settings/appearance?ok=theme", http.StatusSeeOther)
}
