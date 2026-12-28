package main

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
)

type TasksPage struct {
	Base
	Tasks         []*TaskView
	Recurring     []*TaskView
	Subjects      []Subject
	Campaigns     []*Project
	FilterSubject string
	FilterProject string
	FilterStatus  string
	FilterQuery   string
	FilterOverdue bool
	HasFilters    bool
}

func (a *App) handleTasks(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	now := a.now()
	q := r.URL.Query()
	fSubject := strings.TrimSpace(q.Get("subject"))
	fProject := strings.TrimSpace(q.Get("project"))
	fStatus := strings.TrimSpace(q.Get("status"))
	fQuery := strings.TrimSpace(q.Get("q"))
	fOverdue := q.Get("overdue") == "1" || q.Get("overdue") == "true"
	if fStatus != "active" && fStatus != "completed" {
		fStatus = "all"
	}
	day := dayInfoAt(now, u.Timezone)

	var where []string
	var args []any
	if fSubject != "" {
		if sid, err := strconv.ParseInt(fSubject, 10, 64); err == nil && sid > 0 {
			where = append(where, `(EXISTS (SELECT 1 FROM task_subjects ts WHERE ts.task_id = t.id AND ts.subject_id = ?)
				OR EXISTS (SELECT 1 FROM project_subjects ps WHERE ps.project_id = t.project_id AND ps.subject_id = ?))`)
			args = append(args, sid, sid)
		} else {
			fSubject = ""
		}
	}
	if fProject == "none" {
		where = append(where, `t.project_id IS NULL`)
	} else if fProject != "" {
		if pid, err := strconv.ParseInt(fProject, 10, 64); err == nil && pid > 0 {
			where = append(where, `t.project_id = ?`)
			args = append(args, pid)
		} else {
			fProject = ""
		}
	}
	switch fStatus {
	case "active":
		where = append(where, `t.completed_at IS NULL`)
	case "completed":
		where = append(where, `t.completed_at IS NOT NULL`)
	}
	if fOverdue {
		where = append(where, `t.completed_at IS NULL AND `+overdueCond)
		args = append(args, day.Today, day.Today)
	}
	if fQuery != "" {
		where = append(where, `(t.title LIKE ? ESCAPE '\' OR t.description_md LIKE ? ESCAPE '\')`)
		pat := likeEscape(fQuery)
		args = append(args, pat, pat)
	}
	order := `t.completed_at IS NOT NULL ASC, (t.due_date IS NULL) ASC, t.due_date ASC, t.sort_order ASC, t.id ASC`
	if fStatus == "completed" {
		order = `t.completed_at DESC, t.id DESC`
	}

	tasks, err := queryTasks(a.db, u, now, strings.Join(where, " AND "), args, order, 0)
	if err != nil {
		a.logger.Printf("tasks query: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not load quests.")
		return
	}
	recurring, err := listRecurringTemplates(a.db, u, now, nil)
	if err != nil {
		a.logger.Printf("tasks recurring: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not load repeating quests.")
		return
	}
	subjects, err := listSubjects(a.db, u.ID)
	if err != nil {
		a.logger.Printf("tasks subjects: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not load guilds.")
		return
	}
	campaigns, err := listProjects(a.db, u.ID, nil)
	if err != nil {
		a.logger.Printf("tasks campaigns: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not load campaigns.")
		return
	}
	page := TasksPage{
		Base:          a.base(r, "Quest Log", "tasks"),
		Tasks:         tasks,
		Recurring:     recurring,
		Subjects:      subjects,
		Campaigns:     campaigns,
		FilterSubject: fSubject,
		FilterProject: fProject,
		FilterStatus:  fStatus,
		FilterQuery:   fQuery,
		FilterOverdue: fOverdue,
		HasFilters:    fSubject != "" || fProject != "" || fStatus != "all" || fQuery != "" || fOverdue,
	}
	a.renderPage(w, r, "tasks", page)
}

type TaskForm struct {
	Title         string
	DescriptionMD string
	ProjectID     string
	ScheduledDate string
	DueDate       string
	SortOrder     string
	SubjectIDs    []int64
	Recurrence    string
	RepeatUntil   string
	RepeatDays    []string
}

func (f TaskForm) HasSubject(id int64) bool {
	for _, sid := range f.SubjectIDs {
		if sid == id {
			return true
		}
	}
	return false
}

func (f TaskForm) HasRepeatDay(token string) bool {
	for _, d := range f.RepeatDays {
		if d == token {
			return true
		}
	}
	return false
}

func allRepeatDays() []string {
	return append([]string(nil), weekdayTokens...)
}

type TaskFormPage struct {
	Base
	Task       *TaskView
	IsNew      bool
	ShowRepeat bool
	Subjects   []Subject
	Campaigns  []*Project
	Form       TaskForm
	Error      string
}

func (a *App) taskFormData(r *http.Request, title string) (TaskFormPage, error) {
	u := currentUser(r)
	subjects, err := listSubjects(a.db, u.ID)
	if err != nil {
		return TaskFormPage{}, err
	}
	campaigns, err := listProjects(a.db, u.ID, nil)
	if err != nil {
		return TaskFormPage{}, err
	}
	return TaskFormPage{Base: a.base(r, title, "tasks"), Subjects: subjects, Campaigns: campaigns}, nil
}

func (a *App) handleTaskNewGet(w http.ResponseWriter, r *http.Request) {
	page, err := a.taskFormData(r, "New Quest")
	if err != nil {
		a.logger.Printf("task form data: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not load the quest editor.")
		return
	}
	page.IsNew = true
	page.ShowRepeat = true
	page.Form.Recurrence = "none"
	page.Form.RepeatDays = allRepeatDays()
	if pid := r.URL.Query().Get("project"); pid != "" {
		if id, ok := formInt64(pid); ok {
			if p, err := getProject(a.db, currentUser(r).ID, id); err == nil {
				page.Form.ProjectID = strconv.FormatInt(p.ID, 10)
			}
		}
	}
	a.renderPage(w, r, "task_form", page)
}

func parseTaskForm(r *http.Request, today string) (TaskForm, TaskInput, string) {
	f := TaskForm{
		Title:         strings.TrimSpace(r.FormValue("title")),
		DescriptionMD: strings.ReplaceAll(r.FormValue("description_md"), "\r\n", "\n"),
		ProjectID:     strings.TrimSpace(r.FormValue("project_id")),
		ScheduledDate: strings.TrimSpace(r.FormValue("scheduled_date")),
		DueDate:       strings.TrimSpace(r.FormValue("due_date")),
		SortOrder:     strings.TrimSpace(r.FormValue("sort_order")),
		Recurrence:    strings.ToLower(strings.TrimSpace(r.FormValue("recurrence"))),
		RepeatUntil:   strings.TrimSpace(r.FormValue("repeat_until")),
	}
	if f.Recurrence == "" {
		f.Recurrence = "none"
	}
	for _, d := range r.Form["repeat_days"] {
		if tok := strings.ToUpper(strings.TrimSpace(d)); tok != "" {
			f.RepeatDays = append(f.RepeatDays, tok)
		}
	}
	var in TaskInput
	if f.Title == "" {
		return f, in, "Quest title is required."
	}
	if len([]rune(f.Title)) > 200 {
		return f, in, "Quest title must be 200 characters or fewer."
	}
	if len(f.DescriptionMD) > 50000 {
		return f, in, "Description is too long."
	}
	switch f.Recurrence {
	case "none", "daily", "weekly":
	default:
		return f, in, "Unknown repeat option."
	}
	sched, err := parseOptionalDate(f.ScheduledDate)
	if err != nil {
		return f, in, "Scheduled date must be a valid YYYY-MM-DD date."
	}
	due, err := parseOptionalDate(f.DueDate)
	if err != nil {
		return f, in, "Due date must be a valid YYYY-MM-DD date."
	}
	var projectID *int64
	if f.ProjectID != "" {
		pid, ok := formInt64(f.ProjectID)
		if !ok {
			return f, in, "Selected campaign is invalid."
		}
		projectID = &pid
	}
	for _, s := range r.Form["subject_ids"] {
		if id, ok := formInt64(s); ok {
			f.SubjectIDs = append(f.SubjectIDs, id)
		}
	}

	recurrence := f.Recurrence
	repeatDays := ""
	var repeatEnd *string
	if recurrence != "none" {
		// Validate posted repeat days; empty means "use the default".
		raw := strings.Join(f.RepeatDays, ",")
		if raw != "" {
			norm, ok := normalizeDaysOfWeek(raw)
			if !ok {
				return f, in, "Repeat days are invalid."
			}
			repeatDays = norm
		} else if recurrence == "daily" {
			repeatDays = strings.Join(weekdayTokens, ",")
		} else {
			baseDay := today
			if sched != nil {
				baseDay = *sched
			}
			repeatDays = weekdayToken(parseDay(baseDay).Weekday())
		}
		if f.RepeatUntil != "" {
			until, err := parseOptionalDate(f.RepeatUntil)
			if err != nil {
				return f, in, "Repeat until must be a valid YYYY-MM-DD date."
			}
			repeatEnd = until
		}
		// A repeating quest's scheduled date is its first repeat day.
		if sched == nil {
			s := today
			sched = &s
		}
		if repeatEnd != nil && *repeatEnd < *sched {
			return f, in, "Repeat until must be on or after the start date."
		}
		due = nil
		f.RepeatDays = strings.Split(repeatDays, ",")
		f.RepeatUntil = strVal(repeatEnd)
		f.ScheduledDate = strVal(sched)
	} else {
		f.RepeatDays = nil
		f.RepeatUntil = ""
	}

	in = TaskInput{
		Title:          f.Title,
		DescriptionMD:  f.DescriptionMD,
		ProjectID:      projectID,
		ScheduledDate:  sched,
		DueDate:        due,
		SortOrder:      formInt(f.SortOrder, 0),
		SubjectIDs:     f.SubjectIDs,
		Recurrence:     recurrence,
		RecurrenceDays: repeatDays,
		RecurrenceEnd:  repeatEnd,
	}
	return f, in, ""
}

func taskFormFromView(v *TaskView) TaskForm {
	f := TaskForm{
		Title:         v.Title,
		DescriptionMD: v.DescriptionMD,
		ScheduledDate: strVal(v.ScheduledDate),
		DueDate:       strVal(v.DueDate),
		SortOrder:     strconv.Itoa(v.SortOrder),
		Recurrence:    "none",
		RepeatDays:    allRepeatDays(),
	}
	if v.ProjectID != nil {
		f.ProjectID = strconv.FormatInt(*v.ProjectID, 10)
	}
	for _, s := range v.Direct {
		f.SubjectIDs = append(f.SubjectIDs, s.ID)
	}
	if v.IsTemplate {
		f.Recurrence = v.Recurrence
		f.RepeatUntil = strVal(v.RecurrenceEnd)
		f.RepeatDays = nil
		for _, d := range strings.Split(v.RecurrenceDays, ",") {
			if tok := strings.TrimSpace(d); tok != "" {
				f.RepeatDays = append(f.RepeatDays, tok)
			}
		}
		if len(f.RepeatDays) == 0 {
			f.RepeatDays = allRepeatDays()
		}
	}
	return f
}

func (a *App) handleTaskNewPost(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	today := dayInfoAt(a.now(), u.Timezone).Today
	form, in, msg := parseTaskForm(r, today)
	if msg == "" {
		id, err := createTask(a.db, u.ID, in, utcStamp(a.now()))
		if err == nil {
			if in.Recurrence != "none" {
				if err := refreshRecurringOccurrences(a.db, u, id, a.now()); err != nil {
					a.logger.Printf("ensure recurring occurrence: %v", err)
				}
			}
			http.Redirect(w, r, "/tasks/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
			return
		}
		if errors.Is(err, ErrBadInput) {
			msg = "A selected campaign or guild does not exist."
		} else {
			a.logger.Printf("create task: %v", err)
			a.renderError(w, r, http.StatusInternalServerError, "Could not save the quest.")
			return
		}
	}
	page, err := a.taskFormData(r, "New Quest")
	if err != nil {
		a.renderError(w, r, http.StatusInternalServerError, "Could not load the quest editor.")
		return
	}
	page.IsNew = true
	page.ShowRepeat = true
	page.Form = form
	page.Error = msg
	a.renderStatus(w, r, http.StatusBadRequest, "task_form", page)
}

func (a *App) renderTaskForm(w http.ResponseWriter, r *http.Request, u *User, taskID int64, isNew bool, form TaskForm, msg string, status int) {
	title := "New Quest"
	if !isNew {
		title = "Quest"
	}
	page, err := a.taskFormData(r, title)
	if err != nil {
		a.logger.Printf("task form data: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not load the quest editor.")
		return
	}
	page.Base = a.base(r, title, "tasks")
	if !isNew {
		v, err := getTaskView(a.db, u, taskID, a.now())
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				a.renderError(w, r, http.StatusNotFound, "Quest not found.")
			} else {
				a.logger.Printf("task view: %v", err)
				a.renderError(w, r, http.StatusInternalServerError, "Could not load the quest.")
			}
			return
		}
		page.Task = v
		page.Base.Title = v.Title
	}
	page.IsNew = isNew
	page.ShowRepeat = isNew || page.Task == nil || page.Task.IsTemplate || page.Task.RecurrenceTemplateID == nil
	page.Form = form
	page.Error = msg
	if status == http.StatusOK {
		a.renderPage(w, r, "task_form", page)
	} else {
		a.renderStatus(w, r, status, "task_form", page)
	}
}

func (a *App) handleTaskGet(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, ok := pathID(r)
	if !ok {
		a.renderError(w, r, http.StatusNotFound, "Quest not found.")
		return
	}
	v, err := getTaskView(a.db, u, id, a.now())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			a.renderError(w, r, http.StatusNotFound, "Quest not found.")
		} else {
			a.logger.Printf("task view: %v", err)
			a.renderError(w, r, http.StatusInternalServerError, "Could not load the quest.")
		}
		return
	}
	a.renderTaskForm(w, r, u, id, false, taskFormFromView(v), "", http.StatusOK)
}

func (a *App) handleTaskPost(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, ok := pathID(r)
	if !ok {
		a.renderError(w, r, http.StatusNotFound, "Quest not found.")
		return
	}
	nowTime := a.now()
	now := utcStamp(nowTime)
	today := dayInfoAt(nowTime, u.Timezone).Today
	v, err := getTaskView(a.db, u, id, nowTime)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			a.renderError(w, r, http.StatusNotFound, "Quest not found.")
		} else {
			a.logger.Printf("task view: %v", err)
			a.renderError(w, r, http.StatusInternalServerError, "Could not load the quest.")
		}
		return
	}
	action := r.FormValue("action")
	if action == "" {
		action = "save"
	}
	switch action {
	case "stage_add":
		title := strings.TrimSpace(r.FormValue("stage_title"))
		if title == "" {
			a.renderTaskForm(w, r, u, id, false, taskFormFromView(v), "Objective title is required.", http.StatusBadRequest)
			return
		}
		if len([]rune(title)) > 200 {
			a.renderTaskForm(w, r, u, id, false, taskFormFromView(v), "Objective title must be 200 characters or fewer.", http.StatusBadRequest)
			return
		}
		if _, _, err := addStage(a.db, u.ID, id, title, now); err != nil {
			a.afterTaskMutationError(w, r, err, "Could not add the objective.")
			return
		}
		if v.IsTemplate {
			if err := refreshRecurringOccurrences(a.db, u, id, nowTime); err != nil {
				a.logger.Printf("refresh recurring occurrences: %v", err)
			}
		}
		http.Redirect(w, r, "/tasks/"+strconv.FormatInt(id, 10)+"#objectives", http.StatusSeeOther)
	case "stage_delete":
		sid, ok := formInt64(r.FormValue("stage_id"))
		if !ok {
			a.renderError(w, r, http.StatusBadRequest, "Objective not found.")
			return
		}
		owned := false
		for _, st := range v.Stages {
			if st.ID == sid {
				owned = true
				break
			}
		}
		if !owned {
			a.renderError(w, r, http.StatusNotFound, "Objective not found.")
			return
		}
		if _, err := deleteStage(a.db, u.ID, sid, now); err != nil {
			a.afterTaskMutationError(w, r, err, "Could not delete the objective.")
			return
		}
		if v.IsTemplate {
			if err := refreshRecurringOccurrences(a.db, u, id, nowTime); err != nil {
				a.logger.Printf("refresh recurring occurrences: %v", err)
			}
		}
		http.Redirect(w, r, "/tasks/"+strconv.FormatInt(id, 10)+"#objectives", http.StatusSeeOther)
	case "stage_toggle":
		if v.IsTemplate {
			a.renderTaskForm(w, r, u, id, false, taskFormFromView(v), "Repeating quest templates are completed through their daily occurrences.", http.StatusBadRequest)
			return
		}
		sid, ok := formInt64(r.FormValue("stage_id"))
		if !ok {
			a.renderError(w, r, http.StatusBadRequest, "Objective not found.")
			return
		}
		owned := false
		for _, st := range v.Stages {
			if st.ID == sid {
				owned = true
				break
			}
		}
		if !owned {
			a.renderError(w, r, http.StatusNotFound, "Objective not found.")
			return
		}
		isDone := r.FormValue("is_done") == "true" || r.FormValue("is_done") == "1"
		if _, err := setStageDone(a.db, u.ID, sid, isDone, now); err != nil {
			a.afterTaskMutationError(w, r, err, "Could not update the objective.")
			return
		}
		http.Redirect(w, r, "/tasks/"+strconv.FormatInt(id, 10)+"#objectives", http.StatusSeeOther)
	case "complete":
		if v.IsTemplate {
			a.renderTaskForm(w, r, u, id, false, taskFormFromView(v), "This is a repeating quest template; complete today's occurrence on the Quest Board.", http.StatusBadRequest)
			return
		}
		if len(v.Stages) > 0 {
			a.renderTaskForm(w, r, u, id, false, taskFormFromView(v), "This quest has objectives; clear it by completing its objectives.", http.StatusBadRequest)
			return
		}
		completed := r.FormValue("completed") == "true"
		if _, err := setTaskCompleted(a.db, u.ID, id, completed, now); err != nil {
			a.afterTaskMutationError(w, r, err, "Could not update the quest.")
			return
		}
		http.Redirect(w, r, "/tasks/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
	case "delete":
		if err := deleteTask(a.db, u.ID, id); err != nil {
			a.afterTaskMutationError(w, r, err, "Could not delete the quest.")
			return
		}
		http.Redirect(w, r, "/tasks", http.StatusSeeOther)
	case "save":
		form, in, msg := parseTaskForm(r, today)
		if msg == "" {
			// Editing a single occurrence keeps its series linkage and repeat badge.
			if v.RecurrenceTemplateID != nil {
				in.Recurrence = v.Recurrence
				in.RecurrenceDays = v.RecurrenceDays
				in.RecurrenceEnd = v.RecurrenceEnd
			}
			err := updateTask(a.db, u.ID, id, in, now)
			if err == nil {
				if v.RecurrenceTemplateID == nil {
					if err := refreshRecurringOccurrences(a.db, u, id, nowTime); err != nil {
						a.logger.Printf("refresh recurring occurrences: %v", err)
					}
				}
				http.Redirect(w, r, "/tasks/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
				return
			}
			if errors.Is(err, ErrNotFound) {
				a.renderError(w, r, http.StatusNotFound, "Quest not found.")
				return
			}
			if errors.Is(err, ErrBadInput) {
				msg = "A selected campaign or guild does not exist."
			} else {
				a.logger.Printf("update task: %v", err)
				a.renderError(w, r, http.StatusInternalServerError, "Could not save the quest.")
				return
			}
		}
		a.renderTaskForm(w, r, u, id, false, form, msg, http.StatusBadRequest)
	default:
		a.renderError(w, r, http.StatusBadRequest, "Unknown action.")
	}
}

func (a *App) afterTaskMutationError(w http.ResponseWriter, r *http.Request, err error, msg string) {
	if errors.Is(err, ErrNotFound) {
		a.renderError(w, r, http.StatusNotFound, "Quest not found.")
		return
	}
	if errors.Is(err, ErrTemplate) {
		a.renderError(w, r, http.StatusConflict, "Repeating quest templates are completed through their daily occurrences.")
		return
	}
	a.logger.Printf("task mutation: %v", err)
	a.renderError(w, r, http.StatusInternalServerError, msg)
}
