package main

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
)

type ProjectForm struct {
	Title         string
	DescriptionMD string
	DueDate       string
	SortOrder     string
	SubjectIDs    []int64
}

func (f ProjectForm) HasSubject(id int64) bool {
	for _, sid := range f.SubjectIDs {
		if sid == id {
			return true
		}
	}
	return false
}

type ProjectsPage struct {
	Base
	Projects []*Project
	Archived []*Project
	Subjects []Subject
	Form     ProjectForm
	Error    string
}

type ProjectPage struct {
	Base
	Project  *Project
	Overdue  []*TaskView
	Open     []*TaskView
	Cleared  []*TaskView
	Subjects []Subject
	Form     ProjectForm
	Error    string
}

func parseProjectForm(r *http.Request) (ProjectForm, string, *string, int, []int64) {
	f := ProjectForm{
		Title:         strings.TrimSpace(r.FormValue("title")),
		DescriptionMD: strings.ReplaceAll(r.FormValue("description_md"), "\r\n", "\n"),
		DueDate:       strings.TrimSpace(r.FormValue("due_date")),
		SortOrder:     strings.TrimSpace(r.FormValue("sort_order")),
	}
	for _, s := range r.Form["subject_ids"] {
		if id, ok := formInt64(s); ok {
			f.SubjectIDs = append(f.SubjectIDs, id)
		}
	}
	if f.Title == "" {
		return f, "Campaign title is required.", nil, 0, f.SubjectIDs
	}
	if len([]rune(f.Title)) > 200 {
		return f, "Campaign title must be 200 characters or fewer.", nil, 0, f.SubjectIDs
	}
	if len(f.DescriptionMD) > 50000 {
		return f, "Description is too long.", nil, 0, f.SubjectIDs
	}
	due, err := parseOptionalDate(f.DueDate)
	if err != nil {
		return f, "Due date must be a valid YYYY-MM-DD date.", nil, 0, f.SubjectIDs
	}
	return f, "", due, formInt(f.SortOrder, 0), f.SubjectIDs
}

func projectFormFromView(p *Project) ProjectForm {
	f := ProjectForm{
		Title:         p.Title,
		DescriptionMD: p.DescriptionMD,
		DueDate:       strVal(p.DueDate),
		SortOrder:     strconv.Itoa(p.SortOrder),
	}
	for _, s := range p.Subjects {
		f.SubjectIDs = append(f.SubjectIDs, s.ID)
	}
	return f
}

func (a *App) projectsPageData(r *http.Request, title string) (ProjectsPage, error) {
	u := currentUser(r)
	active, err := listProjects(a.db, u.ID, ptrBool(false))
	if err != nil {
		return ProjectsPage{}, err
	}
	archived, err := listProjects(a.db, u.ID, ptrBool(true))
	if err != nil {
		return ProjectsPage{}, err
	}
	subjects, err := listSubjects(a.db, u.ID)
	if err != nil {
		return ProjectsPage{}, err
	}
	return ProjectsPage{
		Base:     a.base(r, title, "projects"),
		Projects: active,
		Archived: archived,
		Subjects: subjects,
	}, nil
}

func (a *App) handleProjects(w http.ResponseWriter, r *http.Request) {
	page, err := a.projectsPageData(r, "Campaigns")
	if err != nil {
		a.logger.Printf("projects page: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not load campaigns.")
		return
	}
	a.renderPage(w, r, "projects", page)
}

func (a *App) handleProjectsPost(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	form, msg, due, sortOrder, subjectIDs := parseProjectForm(r)
	if msg == "" {
		id, err := createProject(a.db, u.ID, form.Title, form.DescriptionMD, due, sortOrder, subjectIDs, utcStamp(a.now()))
		if err == nil {
			http.Redirect(w, r, "/projects/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
			return
		}
		if errors.Is(err, ErrBadInput) {
			msg = "A selected guild does not exist."
		} else {
			a.logger.Printf("create project: %v", err)
			a.renderError(w, r, http.StatusInternalServerError, "Could not save the campaign.")
			return
		}
	}
	page, err := a.projectsPageData(r, "Campaigns")
	if err != nil {
		a.renderError(w, r, http.StatusInternalServerError, "Could not load campaigns.")
		return
	}
	page.Form = form
	page.Error = msg
	a.renderStatus(w, r, http.StatusBadRequest, "projects", page)
}

func (a *App) projectPageData(r *http.Request, projectID int64, form ProjectForm, msg string) (ProjectPage, error) {
	u := currentUser(r)
	p, err := getProject(a.db, u.ID, projectID)
	if err != nil {
		return ProjectPage{}, err
	}
	subs, err := projectSubjects(a.db, u.ID, projectID)
	if err != nil {
		return ProjectPage{}, err
	}
	p.Subjects = subs
	p.Progress, p.TotalTasks, p.ClearedTasks, err = projectProgress(a.db, u.ID, projectID)
	if err != nil {
		return ProjectPage{}, err
	}
	subjects, err := listSubjects(a.db, u.ID)
	if err != nil {
		return ProjectPage{}, err
	}
	tasks, err := queryTasks(a.db, u, a.now(), `t.project_id = ?`, []any{projectID},
		`t.completed_at IS NOT NULL ASC, (t.due_date IS NULL) ASC, t.due_date ASC, t.sort_order ASC, t.completed_at DESC, t.id ASC`, 0)
	if err != nil {
		return ProjectPage{}, err
	}
	page := ProjectPage{
		Base:     a.base(r, p.Title, "projects"),
		Project:  p,
		Subjects: subjects,
		Form:     form,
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
	return page, nil
}

func (a *App) handleProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		a.renderError(w, r, http.StatusNotFound, "Campaign not found.")
		return
	}
	u := currentUser(r)
	p, err := getProject(a.db, u.ID, id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			a.renderError(w, r, http.StatusNotFound, "Campaign not found.")
		} else {
			a.logger.Printf("project page: %v", err)
			a.renderError(w, r, http.StatusInternalServerError, "Could not load the campaign.")
		}
		return
	}
	page, err := a.projectPageData(r, id, projectFormFromView(p), "")
	if err != nil {
		a.logger.Printf("project page: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not load the campaign.")
		return
	}
	a.renderPage(w, r, "project", page)
}

func (a *App) handleProjectPost(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, ok := pathID(r)
	if !ok {
		a.renderError(w, r, http.StatusNotFound, "Campaign not found.")
		return
	}
	now := utcStamp(a.now())
	action := r.FormValue("action")
	if action == "" {
		action = "save"
	}
	switch action {
	case "save":
		form, msg, due, sortOrder, subjectIDs := parseProjectForm(r)
		if msg == "" {
			err := updateProject(a.db, u.ID, id, form.Title, form.DescriptionMD, due, sortOrder, subjectIDs, now)
			if err == nil {
				http.Redirect(w, r, "/projects/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
				return
			}
			if errors.Is(err, ErrNotFound) {
				a.renderError(w, r, http.StatusNotFound, "Campaign not found.")
				return
			}
			if errors.Is(err, ErrBadInput) {
				msg = "A selected guild does not exist."
			} else {
				a.logger.Printf("update project: %v", err)
				a.renderError(w, r, http.StatusInternalServerError, "Could not save the campaign.")
				return
			}
		}
		page, err := a.projectPageData(r, id, form, msg)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				a.renderError(w, r, http.StatusNotFound, "Campaign not found.")
			} else {
				a.renderError(w, r, http.StatusInternalServerError, "Could not load the campaign.")
			}
			return
		}
		a.renderStatus(w, r, http.StatusBadRequest, "project", page)
	case "archive", "unarchive":
		if err := setProjectArchived(a.db, u.ID, id, action == "archive", now); err != nil {
			a.projectMutationError(w, r, err)
			return
		}
		http.Redirect(w, r, "/projects/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
	case "delete":
		if err := deleteProject(a.db, u.ID, id); err != nil {
			a.projectMutationError(w, r, err)
			return
		}
		http.Redirect(w, r, "/projects", http.StatusSeeOther)
	default:
		a.renderError(w, r, http.StatusBadRequest, "Unknown action.")
	}
}

func (a *App) projectMutationError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, ErrNotFound) {
		a.renderError(w, r, http.StatusNotFound, "Campaign not found.")
		return
	}
	a.logger.Printf("project mutation: %v", err)
	a.renderError(w, r, http.StatusInternalServerError, "Could not update the campaign.")
}
