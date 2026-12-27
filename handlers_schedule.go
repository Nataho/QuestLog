package main

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
)

type BlockForm struct {
	ID           int64
	SubjectID    string
	Title        string
	DaysSelected map[string]bool
	StartTime    string
	EndTime      string
	Location     string
	Notes        string
	TermStart    string
	TermEnd      string
}

func (f BlockForm) HasDay(token string) bool {
	return f.DaysSelected[token]
}

type SchedulePage struct {
	Base
	Timetable Timetable
	Blocks    []ScheduleBlock
	Subjects  []Subject
	Form      BlockForm
	Editing   bool
	Error     string
}

func defaultBlockForm(u *User, now DayInfo) BlockForm {
	termStart := now.Today
	if u.DefaultTermStart != nil && validDay(*u.DefaultTermStart) {
		termStart = *u.DefaultTermStart
	}
	termEnd := addDays(termStart, 126)
	if u.DefaultTermEnd != nil && validDay(*u.DefaultTermEnd) {
		termEnd = *u.DefaultTermEnd
	}
	return BlockForm{
		DaysSelected: map[string]bool{},
		StartTime:    "09:00",
		EndTime:      "10:00",
		TermStart:    termStart,
		TermEnd:      termEnd,
	}
}

func blockFormFromBlock(b ScheduleBlock) BlockForm {
	f := BlockForm{
		ID:           b.ID,
		Title:        b.Title,
		DaysSelected: map[string]bool{},
		StartTime:    b.StartTime,
		EndTime:      b.EndTime,
		Location:     b.Location,
		Notes:        b.Notes,
		TermStart:    b.TermStart,
		TermEnd:      b.TermEnd,
	}
	if b.SubjectID != nil {
		f.SubjectID = strconv.FormatInt(*b.SubjectID, 10)
	}
	for _, tok := range strings.Split(b.DaysOfWeek, ",") {
		f.DaysSelected[strings.TrimSpace(tok)] = true
	}
	return f
}

func (a *App) schedulePageData(r *http.Request, form BlockForm, editing bool, msg string) (SchedulePage, error) {
	u := currentUser(r)
	blocks, err := listScheduleBlocks(a.db, u.ID)
	if err != nil {
		return SchedulePage{}, err
	}
	subjects, err := listSubjects(a.db, u.ID)
	if err != nil {
		return SchedulePage{}, err
	}
	return SchedulePage{
		Base:      a.base(r, "Timetable", "schedule"),
		Timetable: buildTimetable(blocks),
		Blocks:    blocks,
		Subjects:  subjects,
		Form:      form,
		Editing:   editing,
		Error:     msg,
	}, nil
}

func (a *App) handleSchedule(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	form := defaultBlockForm(u, dayInfoAt(a.now(), u.Timezone))
	editing := false
	if editStr := r.URL.Query().Get("edit"); editStr != "" {
		if id, err := strconv.ParseInt(editStr, 10, 64); err == nil && id > 0 {
			blocks, err := listScheduleBlocks(a.db, u.ID)
			if err == nil {
				for _, b := range blocks {
					if b.ID == id {
						form = blockFormFromBlock(b)
						editing = true
						break
					}
				}
			}
		}
	}
	page, err := a.schedulePageData(r, form, editing, "")
	if err != nil {
		a.logger.Printf("schedule page: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not load the timetable.")
		return
	}
	a.renderPage(w, r, "schedule", page)
}

func parseBlockForm(r *http.Request) (BlockForm, BlockInput, string) {
	f := BlockForm{
		SubjectID:    strings.TrimSpace(r.FormValue("subject_id")),
		Title:        strings.TrimSpace(r.FormValue("title")),
		DaysSelected: map[string]bool{},
		StartTime:    strings.TrimSpace(r.FormValue("start_time")),
		EndTime:      strings.TrimSpace(r.FormValue("end_time")),
		Location:     strings.TrimSpace(r.FormValue("location")),
		Notes:        strings.ReplaceAll(strings.TrimSpace(r.FormValue("notes")), "\r\n", "\n"),
		TermStart:    strings.TrimSpace(r.FormValue("term_start")),
		TermEnd:      strings.TrimSpace(r.FormValue("term_end")),
	}
	if idStr := r.FormValue("id"); idStr != "" {
		if id, err := strconv.ParseInt(idStr, 10, 64); err == nil && id > 0 {
			f.ID = id
		}
	}
	var in BlockInput
	in.ID = f.ID
	if f.Title == "" {
		return f, in, "Class title is required."
	}
	if len([]rune(f.Title)) > 200 {
		return f, in, "Class title must be 200 characters or fewer."
	}
	if len([]rune(f.Location)) > 200 {
		return f, in, "Location must be 200 characters or fewer."
	}
	if len(f.Notes) > 2000 {
		return f, in, "Notes are too long."
	}
	for _, d := range r.Form["days"] {
		f.DaysSelected[strings.ToUpper(strings.TrimSpace(d))] = true
	}
	var raw []string
	for _, tok := range weekdayTokens {
		if f.DaysSelected[tok] {
			raw = append(raw, tok)
		}
	}
	days, ok := normalizeDaysOfWeek(strings.Join(raw, ","))
	if !ok {
		return f, in, "Pick at least one day of the week."
	}
	if !validTimeHM(f.StartTime) || !validTimeHM(f.EndTime) {
		return f, in, "Start and end times must be HH:MM (24-hour)."
	}
	if hmMinutes(f.EndTime) <= hmMinutes(f.StartTime) {
		return f, in, "End time must be after start time."
	}
	if !validDay(f.TermStart) || !validDay(f.TermEnd) {
		return f, in, "Term start and end must be valid YYYY-MM-DD dates."
	}
	if f.TermStart > f.TermEnd {
		return f, in, "Term end must be on or after term start."
	}
	var subjectID *int64
	if f.SubjectID != "" {
		sid, ok := formInt64(f.SubjectID)
		if !ok {
			return f, in, "Selected guild is invalid."
		}
		subjectID = &sid
	}
	in = BlockInput{
		ID:         f.ID,
		SubjectID:  subjectID,
		Title:      f.Title,
		DaysOfWeek: days,
		StartTime:  f.StartTime,
		EndTime:    f.EndTime,
		Location:   f.Location,
		Notes:      f.Notes,
		TermStart:  f.TermStart,
		TermEnd:    f.TermEnd,
	}
	return f, in, ""
}

func (a *App) handleSchedulePost(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	now := utcStamp(a.now())
	action := r.FormValue("action")
	if action == "" {
		action = "save"
	}
	if action == "delete" {
		id, ok := formInt64(r.FormValue("id"))
		if !ok {
			a.renderError(w, r, http.StatusBadRequest, "Class block not found.")
			return
		}
		if err := deleteBlock(a.db, u.ID, id); err != nil {
			if errors.Is(err, ErrNotFound) {
				a.renderError(w, r, http.StatusNotFound, "Class block not found.")
				return
			}
			a.logger.Printf("delete block: %v", err)
			a.renderError(w, r, http.StatusInternalServerError, "Could not delete the class block.")
			return
		}
		http.Redirect(w, r, "/schedule", http.StatusSeeOther)
		return
	}
	if action != "save" {
		a.renderError(w, r, http.StatusBadRequest, "Unknown action.")
		return
	}
	form, in, msg := parseBlockForm(r)
	if msg == "" && in.SubjectID != nil {
		if _, err := getSubject(a.db, u.ID, *in.SubjectID); err != nil {
			if errors.Is(err, ErrNotFound) {
				msg = "Selected guild was not found."
			} else {
				a.logger.Printf("block subject lookup: %v", err)
				a.renderError(w, r, http.StatusInternalServerError, "Could not save the class block.")
				return
			}
		}
	}
	editing := in.ID > 0
	if msg == "" {
		if editing {
			err := updateBlock(a.db, u.ID, in, now)
			if err == nil {
				http.Redirect(w, r, "/schedule", http.StatusSeeOther)
				return
			}
			if errors.Is(err, ErrNotFound) {
				a.renderError(w, r, http.StatusNotFound, "Class block not found.")
				return
			}
			a.logger.Printf("update block: %v", err)
			a.renderError(w, r, http.StatusInternalServerError, "Could not save the class block.")
			return
		}
		if _, err := createBlock(a.db, u.ID, in, now); err == nil {
			http.Redirect(w, r, "/schedule", http.StatusSeeOther)
			return
		} else {
			a.logger.Printf("create block: %v", err)
			a.renderError(w, r, http.StatusInternalServerError, "Could not save the class block.")
			return
		}
	}
	page, err := a.schedulePageData(r, form, editing, msg)
	if err != nil {
		a.renderError(w, r, http.StatusInternalServerError, "Could not load the timetable.")
		return
	}
	a.renderStatus(w, r, http.StatusBadRequest, "schedule", page)
}
