package main

import (
	"errors"
	"io"
	"net/http"
	"strings"
)

func apiMutationError(w http.ResponseWriter, err error, fallback string) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "not found")
	case errors.Is(err, ErrHasStages):
		writeJSONError(w, http.StatusConflict, "quest has objectives; update objectives instead")
	case errors.Is(err, ErrTemplate):
		writeJSONError(w, http.StatusConflict, "repeating quests are completed through their daily occurrences")
	case errors.Is(err, ErrBadInput):
		writeJSONError(w, http.StatusBadRequest, "invalid input")
	default:
		_ = fallback
		writeJSONError(w, http.StatusInternalServerError, "internal error")
	}
}

func (a *App) handleAPIStagePatch(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	stageID, ok := pathID(r)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not found")
		return
	}
	var body struct {
		IsDone *bool `json:"is_done"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.IsDone == nil {
		writeJSONError(w, http.StatusBadRequest, "is_done is required")
		return
	}
	res, err := setStageDone(a.db, u.ID, stageID, *body.IsDone, utcStamp(a.now()))
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			a.logger.Printf("stage patch: %v", err)
		}
		apiMutationError(w, err, "could not update objective")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (a *App) handleAPIComplete(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	taskID, ok := pathID(r)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not found")
		return
	}
	var body struct {
		Completed *bool `json:"completed"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.Completed == nil {
		writeJSONError(w, http.StatusBadRequest, "completed is required")
		return
	}
	res, err := setTaskCompleted(a.db, u.ID, taskID, *body.Completed, utcStamp(a.now()))
	if err != nil {
		if !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrHasStages) {
			a.logger.Printf("task complete: %v", err)
		}
		apiMutationError(w, err, "could not update quest")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (a *App) handleAPIReschedule(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	taskID, ok := pathID(r)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "not found")
		return
	}
	today := dayInfoAt(a.now(), u.Timezone).Today
	date := today
	var body struct {
		ScheduledDate *string `json:"scheduled_date"`
	}
	if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.ScheduledDate != nil {
		d := strings.TrimSpace(*body.ScheduledDate)
		if !validDay(d) {
			writeJSONError(w, http.StatusBadRequest, "scheduled_date must be YYYY-MM-DD")
			return
		}
		date = d
	}
	if err := rescheduleTask(a.db, u.ID, taskID, date, utcStamp(a.now())); err != nil {
		if !errors.Is(err, ErrNotFound) {
			a.logger.Printf("task reschedule: %v", err)
		}
		apiMutationError(w, err, "could not reschedule quest")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task_id": taskID, "scheduled_date": date})
}

func (a *App) handleAPIQuickAdd(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	today := dayInfoAt(a.now(), u.Timezone).Today
	var body struct {
		Title         string  `json:"title"`
		DueDate       *string `json:"due_date"`
		ScheduledDate *string `json:"scheduled_date"`
		ProjectID     *int64  `json:"project_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	title := strings.TrimSpace(body.Title)
	if title == "" {
		writeJSONError(w, http.StatusBadRequest, "title is required")
		return
	}
	if len([]rune(title)) > 200 {
		writeJSONError(w, http.StatusBadRequest, "title must be 200 characters or fewer")
		return
	}
	var due *string
	if body.DueDate != nil && strings.TrimSpace(*body.DueDate) != "" {
		d := strings.TrimSpace(*body.DueDate)
		if !validDay(d) {
			writeJSONError(w, http.StatusBadRequest, "due_date must be YYYY-MM-DD")
			return
		}
		due = &d
	}
	sched := today
	if body.ScheduledDate != nil && strings.TrimSpace(*body.ScheduledDate) != "" {
		d := strings.TrimSpace(*body.ScheduledDate)
		if !validDay(d) {
			writeJSONError(w, http.StatusBadRequest, "scheduled_date must be YYYY-MM-DD")
			return
		}
		sched = d
	}
	var projectID *int64
	if body.ProjectID != nil {
		if *body.ProjectID <= 0 {
			writeJSONError(w, http.StatusBadRequest, "invalid project_id")
			return
		}
		projectID = body.ProjectID
	}
	id, err := createTask(a.db, u.ID, TaskInput{
		Title:         title,
		ProjectID:     projectID,
		ScheduledDate: &sched,
		DueDate:       due,
	}, utcStamp(a.now()))
	if err != nil {
		if errors.Is(err, ErrBadInput) {
			writeJSONError(w, http.StatusBadRequest, "campaign not found")
			return
		}
		a.logger.Printf("quick add: %v", err)
		writeJSONError(w, http.StatusInternalServerError, "could not create quest")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":             id,
		"title":          title,
		"scheduled_date": sched,
		"due_date":       due,
	})
}
