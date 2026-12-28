package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

var commonTimezones = []string{
	"Asia/Manila", "Asia/Singapore", "Asia/Hong_Kong", "Asia/Taipei", "Asia/Shanghai",
	"Asia/Tokyo", "Asia/Seoul", "Asia/Bangkok", "Asia/Jakarta", "Asia/Kolkata",
	"Asia/Dubai", "Africa/Johannesburg", "Europe/London", "Europe/Berlin", "Europe/Paris",
	"America/New_York", "America/Chicago", "America/Denver", "America/Los_Angeles",
	"America/Sao_Paulo", "Australia/Sydney", "Pacific/Auckland", "UTC",
}

type InviteForm struct {
	MaxUses     string
	ExpiresDays string
}

type SettingsPage struct {
	Base
	Timezones        []string
	DefaultTermStart string
	DefaultTermEnd   string
	Invites          []InviteCode
	InviteForm       InviteForm
	Notice           string
	Error            string
}

func (a *App) settingsPageData(r *http.Request, msg string) (SettingsPage, error) {
	u := currentUser(r)
	fresh, err := getUserByID(a.db.read, u.ID)
	if err != nil {
		return SettingsPage{}, err
	}
	page := SettingsPage{
		Base:             a.base(r, "Outpost Settings", "settings"),
		Timezones:        commonTimezones,
		DefaultTermStart: strVal(fresh.DefaultTermStart),
		DefaultTermEnd:   strVal(fresh.DefaultTermEnd),
		InviteForm:       InviteForm{MaxUses: "1", ExpiresDays: "7"},
		Error:            msg,
	}
	switch r.URL.Query().Get("ok") {
	case "profile":
		page.Notice = "Adventurer profile saved."
	case "password":
		page.Notice = "Password updated."
	case "invite":
		page.Notice = "Guild Invite created."
	case "invite_deleted":
		page.Notice = "Guild Invite revoked."
	}
	if fresh.IsAdmin {
		invites, err := listInvites(a.db)
		if err != nil {
			return SettingsPage{}, err
		}
		page.Invites = invites
	}
	return page, nil
}

func (a *App) handleSettings(w http.ResponseWriter, r *http.Request) {
	page, err := a.settingsPageData(r, "")
	if err != nil {
		a.logger.Printf("settings page: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not load settings.")
		return
	}
	a.renderPage(w, r, "settings", page)
}

func (a *App) handleSettingsPost(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	now := a.now().UTC()
	action := r.FormValue("action")
	renderErr := func(status int, msg string, mutate func(*SettingsPage)) {
		page, err := a.settingsPageData(r, msg)
		if err != nil {
			a.renderError(w, r, http.StatusInternalServerError, "Could not load settings.")
			return
		}
		page.Notice = ""
		if mutate != nil {
			mutate(&page)
		}
		a.renderStatus(w, r, status, "settings", page)
	}

	switch action {
	case "profile":
		tz := strings.TrimSpace(r.FormValue("timezone"))
		tsStr := strings.TrimSpace(r.FormValue("default_term_start"))
		teStr := strings.TrimSpace(r.FormValue("default_term_end"))
		mutate := func(p *SettingsPage) {
			p.DefaultTermStart = tsStr
			p.DefaultTermEnd = teStr
		}
		if !validTimezone(tz) {
			renderErr(http.StatusBadRequest, "Please choose a valid IANA timezone (for example Asia/Manila).", mutate)
			return
		}
		ts, err := parseOptionalDate(tsStr)
		if err != nil {
			renderErr(http.StatusBadRequest, "Default term start must be a valid YYYY-MM-DD date.", mutate)
			return
		}
		te, err := parseOptionalDate(teStr)
		if err != nil {
			renderErr(http.StatusBadRequest, "Default term end must be a valid YYYY-MM-DD date.", mutate)
			return
		}
		if ts != nil && te != nil && *ts > *te {
			renderErr(http.StatusBadRequest, "Default term end must be on or after default term start.", mutate)
			return
		}
		if err := updateUserProfile(a.db, u.ID, tz, ts, te); err != nil {
			a.logger.Printf("update profile: %v", err)
			a.renderError(w, r, http.StatusInternalServerError, "Could not save settings.")
			return
		}
		http.Redirect(w, r, "/settings?ok=profile", http.StatusSeeOther)

	case "password":
		fresh, err := getUserByID(a.db.read, u.ID)
		if err != nil {
			a.renderError(w, r, http.StatusInternalServerError, "Could not change password.")
			return
		}
		current := r.FormValue("current_password")
		newPw := r.FormValue("new_password")
		confirm := r.FormValue("confirm_password")
		switch {
		case !a.checkPassword(current, fresh.PasswordHash):
			renderErr(http.StatusBadRequest, "Current password is incorrect.", nil)
			return
		case len(newPw) < 8:
			renderErr(http.StatusBadRequest, "New password must be at least 8 characters.", nil)
			return
		case len(newPw) > 200:
			renderErr(http.StatusBadRequest, "New password is too long.", nil)
			return
		case newPw != confirm:
			renderErr(http.StatusBadRequest, "New password and confirmation do not match.", nil)
			return
		}
		hash, err := a.hashPassword(newPw)
		if err != nil {
			a.logger.Printf("hash password: %v", err)
			a.renderError(w, r, http.StatusInternalServerError, "Could not change password.")
			return
		}
		if _, err := a.db.write.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, hash, u.ID); err != nil {
			a.logger.Printf("update password: %v", err)
			a.renderError(w, r, http.StatusInternalServerError, "Could not change password.")
			return
		}
		if err := a.sm.RenewToken(r.Context()); err != nil {
			a.logger.Printf("renew token: %v", err)
		}
		a.sm.Put(r.Context(), "user_id", u.ID)
		http.Redirect(w, r, "/settings?ok=password", http.StatusSeeOther)

	case "invite_create":
		if !u.IsAdmin {
			a.renderError(w, r, http.StatusForbidden, "Only admins can manage Guild Invites.")
			return
		}
		maxUses := formInt(r.FormValue("max_uses"), 1)
		expiresDays := formInt(r.FormValue("expires_days"), 7)
		if maxUses < 1 || maxUses > 100 {
			renderErr(http.StatusBadRequest, "Max uses must be between 1 and 100.", nil)
			return
		}
		if expiresDays < 0 || expiresDays > 365 {
			renderErr(http.StatusBadRequest, "Expiry must be between 0 (never) and 365 days.", nil)
			return
		}
		code, err := generateInviteCode()
		if err != nil {
			a.logger.Printf("generate invite: %v", err)
			a.renderError(w, r, http.StatusInternalServerError, "Could not create the Guild Invite.")
			return
		}
		var expires *string
		if expiresDays > 0 {
			v := utcStamp(now.Add(time.Duration(expiresDays) * 24 * time.Hour))
			expires = &v
		}
		uid := u.ID
		if err := createInvite(a.db, code, &uid, maxUses, expires, utcStamp(now)); err != nil {
			a.logger.Printf("create invite: %v", err)
			a.renderError(w, r, http.StatusInternalServerError, "Could not create the Guild Invite.")
			return
		}
		http.Redirect(w, r, "/settings?ok=invite", http.StatusSeeOther)

	case "invite_delete":
		if !u.IsAdmin {
			a.renderError(w, r, http.StatusForbidden, "Only admins can manage Guild Invites.")
			return
		}
		id, ok := formInt64(r.FormValue("invite_id"))
		if !ok {
			renderErr(http.StatusBadRequest, "Guild Invite not found.", nil)
			return
		}
		if err := deleteInvite(a.db, id); err != nil {
			a.logger.Printf("delete invite: %v", err)
			a.renderError(w, r, http.StatusInternalServerError, "Could not revoke the Guild Invite.")
			return
		}
		http.Redirect(w, r, "/settings?ok=invite_deleted", http.StatusSeeOther)

	default:
		a.renderError(w, r, http.StatusBadRequest, "Unknown action.")
	}
}

// ---------------------------------------------------------------- JSON backup export

type exportUser struct {
	Username         string  `json:"username"`
	Email            string  `json:"email,omitempty"`
	Timezone         string  `json:"timezone"`
	DefaultTermStart *string `json:"default_term_start"`
	DefaultTermEnd   *string `json:"default_term_end"`
	Theme            Theme   `json:"theme"`
	CreatedAt        string  `json:"created_at"`
}

type exportSubject struct {
	ID         int64  `json:"id"`
	Code       string `json:"code"`
	Name       string `json:"name"`
	Color      string `json:"color"`
	IsArchived bool   `json:"is_archived"`
	CreatedAt  string `json:"created_at"`
}

type exportProject struct {
	ID            int64   `json:"id"`
	Title         string  `json:"title"`
	DescriptionMD string  `json:"description_md"`
	DueDate       *string `json:"due_date"`
	IsArchived    bool    `json:"is_archived"`
	SortOrder     int     `json:"sort_order"`
	SubjectIDs    []int64 `json:"subject_ids"`
	CreatedAt     string  `json:"created_at"`
	UpdatedAt     string  `json:"updated_at"`
}

type exportStage struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	IsDone    bool   `json:"is_done"`
	SortOrder int    `json:"sort_order"`
}

type exportTask struct {
	ID                   int64         `json:"id"`
	ProjectID            *int64        `json:"project_id"`
	Title                string        `json:"title"`
	DescriptionMD        string        `json:"description_md"`
	ScheduledDate        *string       `json:"scheduled_date"`
	DueDate              *string       `json:"due_date"`
	CompletedAt          *string       `json:"completed_at"`
	SortOrder            int           `json:"sort_order"`
	Recurrence           string        `json:"recurrence,omitempty"`
	RecurrenceDays       string        `json:"recurrence_days,omitempty"`
	RecurrenceEnd        *string       `json:"recurrence_end"`
	RecurrenceTemplateID *int64        `json:"recurrence_template_id"`
	SubjectIDs           []int64       `json:"subject_ids"`
	Stages               []exportStage `json:"stages"`
	CreatedAt            string        `json:"created_at"`
	UpdatedAt            string        `json:"updated_at"`
}

type exportBlock struct {
	ID         int64  `json:"id"`
	SubjectID  *int64 `json:"subject_id"`
	Title      string `json:"title"`
	DaysOfWeek string `json:"days_of_week"`
	StartTime  string `json:"start_time"`
	EndTime    string `json:"end_time"`
	Location   string `json:"location"`
	Notes      string `json:"notes"`
	TermStart  string `json:"term_start"`
	TermEnd    string `json:"term_end"`
	Sequence   int    `json:"sequence"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

type exportBackup struct {
	Format        string          `json:"format"`
	Version       int             `json:"version"`
	ExportedAt    string          `json:"exported_at"`
	User          exportUser      `json:"user"`
	Subjects      []exportSubject `json:"subjects"`
	Projects      []exportProject `json:"projects"`
	Tasks         []exportTask    `json:"tasks"`
	ScheduleBlock []exportBlock   `json:"schedule_blocks"`
}

func (a *App) handleSettingsExport(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	now := a.now().UTC()
	fresh, err := getUserByID(a.db.read, u.ID)
	if err != nil {
		a.renderError(w, r, http.StatusInternalServerError, "Could not export data.")
		return
	}
	backup := exportBackup{
		Format:     "questlog-backup",
		Version:    1,
		ExportedAt: utcStamp(now),
		User: exportUser{
			Username:         fresh.Username,
			Email:            fresh.Email,
			Timezone:         fresh.Timezone,
			DefaultTermStart: fresh.DefaultTermStart,
			DefaultTermEnd:   fresh.DefaultTermEnd,
			Theme:            themeForUser(fresh).Theme,
			CreatedAt:        fresh.CreatedAt,
		},
		Subjects:      []exportSubject{},
		Projects:      []exportProject{},
		Tasks:         []exportTask{},
		ScheduleBlock: []exportBlock{},
	}
	subjects, err := listSubjects(a.db, u.ID)
	if err != nil {
		a.logger.Printf("export subjects: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not export data.")
		return
	}
	for _, s := range subjects {
		backup.Subjects = append(backup.Subjects, exportSubject{
			ID: s.ID, Code: s.Code, Name: s.Name, Color: s.Color, IsArchived: s.IsArchived, CreatedAt: s.CreatedAt,
		})
	}
	projects, err := listProjects(a.db, u.ID, nil)
	if err != nil {
		a.logger.Printf("export projects: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not export data.")
		return
	}
	for _, p := range projects {
		ep := exportProject{
			ID: p.ID, Title: p.Title, DescriptionMD: p.DescriptionMD, DueDate: p.DueDate,
			IsArchived: p.IsArchived, SortOrder: p.SortOrder, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
			SubjectIDs: []int64{},
		}
		for _, s := range p.Subjects {
			ep.SubjectIDs = append(ep.SubjectIDs, s.ID)
		}
		backup.Projects = append(backup.Projects, ep)
	}
	days := dayInfoAt(now, fresh.Timezone)
	views, err := queryTasksWithTemplates(a.db, fresh, now, ``, nil, `t.id ASC`, 0)
	if err != nil {
		a.logger.Printf("export tasks: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not export data.")
		return
	}
	for _, v := range views {
		et := exportTask{
			ID: v.ID, ProjectID: v.ProjectID, Title: v.Title, DescriptionMD: v.DescriptionMD,
			ScheduledDate: v.ScheduledDate, DueDate: v.DueDate, CompletedAt: v.CompletedAt,
			SortOrder: v.SortOrder, Recurrence: v.Recurrence, RecurrenceDays: v.RecurrenceDays,
			RecurrenceEnd: v.RecurrenceEnd, RecurrenceTemplateID: v.RecurrenceTemplateID,
			SubjectIDs: []int64{}, Stages: []exportStage{},
			CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt,
		}
		for _, s := range v.Direct {
			et.SubjectIDs = append(et.SubjectIDs, s.ID)
		}
		for _, st := range v.Stages {
			et.Stages = append(et.Stages, exportStage{ID: st.ID, Title: st.Title, IsDone: st.IsDone, SortOrder: st.SortOrder})
		}
		backup.Tasks = append(backup.Tasks, et)
	}
	blocks, err := listScheduleBlocks(a.db, u.ID)
	if err != nil {
		a.logger.Printf("export blocks: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not export data.")
		return
	}
	for _, b := range blocks {
		backup.ScheduleBlock = append(backup.ScheduleBlock, exportBlock{
			ID: b.ID, SubjectID: b.SubjectID, Title: b.Title, DaysOfWeek: b.DaysOfWeek,
			StartTime: b.StartTime, EndTime: b.EndTime, Location: b.Location, Notes: b.Notes,
			TermStart: b.TermStart, TermEnd: b.TermEnd, Sequence: b.Sequence,
			CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt,
		})
	}
	body, err := json.MarshalIndent(backup, "", "  ")
	if err != nil {
		a.logger.Printf("export marshal: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not export data.")
		return
	}
	filename := fmt.Sprintf("questlog-backup-%s.json", days.Today)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(body, '\n'))
}
