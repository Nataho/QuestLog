package main

import (
	"errors"
	"net/http"
	"strings"
)

type Swatch struct {
	Hex  string
	Name string
}

// Curated contrast-safe subject swatches; rendered as dots/stripes, never as
// full-width pills competing with the accent colour.
var subjectSwatches = []Swatch{
	{"#1F6FEB", "Ocean Blue"},
	{"#2DA44E", "Forest Green"},
	{"#0E8A8A", "Teal"},
	{"#D29922", "Amber"},
	{"#D1602A", "Ember Orange"},
	{"#C93B76", "Rose"},
	{"#8250DF", "Violet"},
	{"#0891B2", "Sky"},
	{"#6E7781", "Slate"},
}

func validSwatch(color string) bool {
	for _, s := range subjectSwatches {
		if strings.EqualFold(s.Hex, color) {
			return true
		}
	}
	return false
}

func swatchName(color string) string {
	for _, s := range subjectSwatches {
		if strings.EqualFold(s.Hex, color) {
			return s.Name
		}
	}
	return color
}

type SubjectForm struct {
	Code  string
	Name  string
	Color string
}

type SubjectsPage struct {
	Base
	Subjects []*SubjectSummary
	Form     SubjectForm
	Swatches []Swatch
	Error    string
}

type SubjectSummary struct {
	Subject
	OpenCount    int
	ClearedCount int
	Campaigns    int
	Blocks       int
}

type SubjectPage struct {
	Base
	Subject    *Subject
	Form       SubjectForm
	Swatches   []Swatch
	Overdue    []*TaskView
	Open       []*TaskView
	Cleared    []*TaskView
	Projects   []*Project
	Blocks     []ScheduleBlock
	Error      string
	OpenCount  int
	ClearCount int
}

func validateSubjectForm(code, name, color string) (SubjectForm, string) {
	f := SubjectForm{Code: strings.TrimSpace(code), Name: strings.TrimSpace(name), Color: strings.TrimSpace(color)}
	if f.Code == "" {
		return f, "Guild code is required (for example CS 101)."
	}
	if len([]rune(f.Code)) > 20 {
		return f, "Guild code must be 20 characters or fewer."
	}
	if f.Name == "" {
		return f, "Guild name is required."
	}
	if len([]rune(f.Name)) > 100 {
		return f, "Guild name must be 100 characters or fewer."
	}
	if !validSwatch(f.Color) {
		return f, "Please pick one of the colour swatches."
	}
	return f, ""
}

func (a *App) subjectSummary(r *http.Request, title string) (SubjectsPage, error) {
	u := currentUser(r)
	subjects, err := listSubjects(a.db, u.ID)
	if err != nil {
		return SubjectsPage{}, err
	}
	projects, err := listProjects(a.db, u.ID, nil)
	if err != nil {
		return SubjectsPage{}, err
	}
	blocks, err := listScheduleBlocks(a.db, u.ID)
	if err != nil {
		return SubjectsPage{}, err
	}
	allTasks, err := queryTasks(a.db, u, a.now(), ``, nil, `t.id ASC`, 0)
	if err != nil {
		return SubjectsPage{}, err
	}
	page := SubjectsPage{
		Base:     a.base(r, title, "subjects"),
		Swatches: subjectSwatches,
		Form:     SubjectForm{Color: subjectSwatches[0].Hex},
	}
	for _, s := range subjects {
		sum := &SubjectSummary{Subject: s}
		for _, t := range allTasks {
			if hasEffectiveSubject(t, s.ID) {
				if t.CompletedAt == nil {
					sum.OpenCount++
				} else {
					sum.ClearedCount++
				}
			}
		}
		for _, p := range projects {
			for _, ps := range p.Subjects {
				if ps.ID == s.ID {
					sum.Campaigns++
					break
				}
			}
		}
		for _, b := range blocks {
			if b.SubjectID != nil && *b.SubjectID == s.ID {
				sum.Blocks++
			}
		}
		page.Subjects = append(page.Subjects, sum)
	}
	return page, nil
}

func hasEffectiveSubject(t *TaskView, subjectID int64) bool {
	for _, s := range t.Direct {
		if s.ID == subjectID {
			return true
		}
	}
	for _, s := range t.Inherited {
		if s.ID == subjectID {
			return true
		}
	}
	return false
}

func (a *App) handleSubjects(w http.ResponseWriter, r *http.Request) {
	page, err := a.subjectSummary(r, "Guilds")
	if err != nil {
		a.logger.Printf("subjects page: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not load guilds.")
		return
	}
	a.renderPage(w, r, "subjects", page)
}

func (a *App) handleSubjectsPost(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	form, msg := validateSubjectForm(r.FormValue("code"), r.FormValue("name"), r.FormValue("color"))
	if msg == "" {
		id, err := createSubject(a.db, u.ID, form.Code, form.Name, form.Color, utcStamp(a.now()))
		if err == nil {
			http.Redirect(w, r, "/subjects/"+itoa(int(id)), http.StatusSeeOther)
			return
		}
		if isUniqueErr(err) {
			msg = "You already have a guild with that code."
		} else {
			a.logger.Printf("create subject: %v", err)
			a.renderError(w, r, http.StatusInternalServerError, "Could not save the guild.")
			return
		}
	}
	page, err := a.subjectSummary(r, "Guilds")
	if err != nil {
		a.renderError(w, r, http.StatusInternalServerError, "Could not load guilds.")
		return
	}
	page.Form = form
	page.Error = msg
	a.renderStatus(w, r, http.StatusBadRequest, "subjects", page)
}

func (a *App) subjectPageData(r *http.Request, id int64, form SubjectForm, msg string) (SubjectPage, error) {
	u := currentUser(r)
	sub, err := getSubject(a.db, u.ID, id)
	if err != nil {
		return SubjectPage{}, err
	}
	tasks, err := queryTasks(a.db, u, a.now(),
		`(EXISTS (SELECT 1 FROM task_subjects ts WHERE ts.task_id = t.id AND ts.subject_id = ?)
		  OR EXISTS (SELECT 1 FROM project_subjects ps WHERE ps.project_id = t.project_id AND ps.subject_id = ?))`,
		[]any{id, id},
		`t.completed_at IS NOT NULL ASC, (t.due_date IS NULL) ASC, t.due_date ASC, t.sort_order ASC, t.completed_at DESC, t.id ASC`, 0)
	if err != nil {
		return SubjectPage{}, err
	}
	projects, err := listProjects(a.db, u.ID, nil)
	if err != nil {
		return SubjectPage{}, err
	}
	blocks, err := listScheduleBlocks(a.db, u.ID)
	if err != nil {
		return SubjectPage{}, err
	}
	page := SubjectPage{
		Base:     a.base(r, sub.Code+" · "+sub.Name, "subjects"),
		Subject:  sub,
		Form:     form,
		Swatches: subjectSwatches,
		Error:    msg,
	}
	for _, t := range tasks {
		switch {
		case t.CompletedAt != nil:
			page.Cleared = append(page.Cleared, t)
		case t.Overdue:
			page.Overdue = append(page.Overdue, t)
		default:
			page.Open = append(page.Open, t)
		}
	}
	for _, p := range projects {
		for _, ps := range p.Subjects {
			if ps.ID == id {
				page.Projects = append(page.Projects, p)
				break
			}
		}
	}
	for _, b := range blocks {
		if b.SubjectID != nil && *b.SubjectID == id {
			page.Blocks = append(page.Blocks, b)
		}
	}
	page.OpenCount = len(page.Open) + len(page.Overdue)
	page.ClearCount = len(page.Cleared)
	return page, nil
}

func (a *App) handleSubject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		a.renderError(w, r, http.StatusNotFound, "Guild not found.")
		return
	}
	u := currentUser(r)
	sub, err := getSubject(a.db, u.ID, id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			a.renderError(w, r, http.StatusNotFound, "Guild not found.")
		} else {
			a.logger.Printf("subject page: %v", err)
			a.renderError(w, r, http.StatusInternalServerError, "Could not load the guild.")
		}
		return
	}
	form := SubjectForm{Code: sub.Code, Name: sub.Name, Color: sub.Color}
	page, err := a.subjectPageData(r, id, form, "")
	if err != nil {
		a.logger.Printf("subject page: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not load the guild.")
		return
	}
	a.renderPage(w, r, "subject", page)
}

func (a *App) handleSubjectPost(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, ok := pathID(r)
	if !ok {
		a.renderError(w, r, http.StatusNotFound, "Guild not found.")
		return
	}
	if _, err := getSubject(a.db, u.ID, id); err != nil {
		if errors.Is(err, ErrNotFound) {
			a.renderError(w, r, http.StatusNotFound, "Guild not found.")
		} else {
			a.renderError(w, r, http.StatusInternalServerError, "Could not load the guild.")
		}
		return
	}
	action := r.FormValue("action")
	if action == "" {
		action = "save"
	}
	switch action {
	case "save":
		form, msg := validateSubjectForm(r.FormValue("code"), r.FormValue("name"), r.FormValue("color"))
		if msg == "" {
			err := updateSubject(a.db, u.ID, id, form.Code, form.Name, form.Color)
			if err == nil {
				http.Redirect(w, r, "/subjects/"+itoa(int(id)), http.StatusSeeOther)
				return
			}
			switch {
			case errors.Is(err, ErrNotFound):
				a.renderError(w, r, http.StatusNotFound, "Guild not found.")
				return
			case isUniqueErr(err):
				msg = "You already have a guild with that code."
			default:
				a.logger.Printf("update subject: %v", err)
				a.renderError(w, r, http.StatusInternalServerError, "Could not save the guild.")
				return
			}
		}
		page, err := a.subjectPageData(r, id, form, msg)
		if err != nil {
			a.renderError(w, r, http.StatusInternalServerError, "Could not load the guild.")
			return
		}
		a.renderStatus(w, r, http.StatusBadRequest, "subject", page)
	case "archive", "unarchive":
		if err := setSubjectArchived(a.db, u.ID, id, action == "archive"); err != nil {
			a.subjectMutationError(w, r, err)
			return
		}
		http.Redirect(w, r, "/subjects/"+itoa(int(id)), http.StatusSeeOther)
	case "delete":
		if err := deleteSubject(a.db, u.ID, id); err != nil {
			a.subjectMutationError(w, r, err)
			return
		}
		http.Redirect(w, r, "/subjects", http.StatusSeeOther)
	default:
		a.renderError(w, r, http.StatusBadRequest, "Unknown action.")
	}
}

func (a *App) subjectMutationError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, ErrNotFound) {
		a.renderError(w, r, http.StatusNotFound, "Guild not found.")
		return
	}
	a.logger.Printf("subject mutation: %v", err)
	a.renderError(w, r, http.StatusInternalServerError, "Could not update the guild.")
}
