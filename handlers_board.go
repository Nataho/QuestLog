package main

import (
	"net/http"
)

type BoardPage struct {
	Base
	Overdue      []*TaskView
	Active       []*TaskView
	Cleared      []*TaskView
	Upcoming     []*TaskView
	Campaigns    []*Project
	Timetable    Timetable
	HasBlocks    bool
	ActiveCount  int
	ClearedCount int
}

func (a *App) handleBoard(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	now := a.now()
	overdue, active, cleared, upcoming, day, err := boardBuckets(a.db, u, now)
	if err != nil {
		a.logger.Printf("board buckets: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not load the Quest Board.")
		return
	}
	projects, err := listProjects(a.db, u.ID, ptrBool(false))
	if err != nil {
		a.logger.Printf("board projects: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not load campaigns.")
		return
	}
	campaigns := projects
	if len(campaigns) > 4 {
		campaigns = campaigns[:4]
	}
	blocks, err := listScheduleBlocks(a.db, u.ID)
	if err != nil {
		a.logger.Printf("board schedule: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not load the timetable.")
		return
	}
	tt := buildTimetable(blocks)

	base := a.base(r, "Quest Board", "board")
	base.Today = day.Today
	page := BoardPage{
		Base:         base,
		Overdue:      overdue,
		Active:       active,
		Cleared:      cleared,
		Upcoming:     upcoming,
		Campaigns:    campaigns,
		Timetable:    tt,
		HasBlocks:    tt.HasBlocks,
		ActiveCount:  len(active),
		ClearedCount: len(cleared),
	}
	a.renderPage(w, r, "board", page)
}

func ptrBool(b bool) *bool { return &b }
