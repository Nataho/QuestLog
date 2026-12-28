package main

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrHasStages = errors.New("quest has objectives")
	ErrBadInput  = errors.New("invalid input")
	ErrTemplate  = errors.New("repeating quest template")
)

type User struct {
	ID               int64
	Username         string
	Email            string
	PasswordHash     string
	Timezone         string
	IsAdmin          bool
	DefaultTermStart *string
	DefaultTermEnd   *string
	CreatedAt        string
	Theme            string
}

type InviteCode struct {
	ID        int64
	Code      string
	CreatedBy *int64
	MaxUses   int
	UsedCount int
	ExpiresAt *string
	CreatedAt string
}

type Subject struct {
	ID         int64
	UserID     int64
	Code       string
	Name       string
	Color      string
	IsArchived bool
	CreatedAt  string
}

type Project struct {
	ID            int64
	UserID        int64
	Title         string
	DescriptionMD string
	DueDate       *string
	IsArchived    bool
	SortOrder     int
	CreatedAt     string
	UpdatedAt     string
	Subjects      []Subject
	Progress      int
	TotalTasks    int
	ClearedTasks  int
}

type Task struct {
	ID                   int64
	UserID               int64
	ProjectID            *int64
	ProjectTitle         string
	Title                string
	DescriptionMD        string
	ScheduledDate        *string
	DueDate              *string
	CompletedAt          *string
	SortOrder            int
	CreatedAt            string
	UpdatedAt            string
	Recurrence           string
	RecurrenceDays       string
	RecurrenceEnd        *string
	RecurrenceTemplateID *int64
}

type Stage struct {
	ID        int64
	TaskID    int64
	Title     string
	IsDone    bool
	SortOrder int
}

type TaskView struct {
	Task
	Direct        []Subject
	Inherited     []Subject
	Stages        []Stage
	Done          int
	Total         int
	Percent       int
	DueHint       string
	Overdue       bool
	OverdueLabel  string
	CompletedHint string
	IsTemplate    bool
	RepeatLabel   string
}

type ScheduleBlock struct {
	ID           int64
	UserID       int64
	SubjectID    *int64
	Title        string
	DaysOfWeek   string
	StartTime    string
	EndTime      string
	Location     string
	Notes        string
	TermStart    string
	TermEnd      string
	Sequence     int
	CreatedAt    string
	UpdatedAt    string
	SubjectCode  string
	SubjectColor string
}

type TaskInput struct {
	Title          string
	DescriptionMD  string
	ProjectID      *int64
	ScheduledDate  *string
	DueDate        *string
	SortOrder      int
	SubjectIDs     []int64
	Recurrence     string
	RecurrenceDays string
	RecurrenceEnd  *string
}

type TaskCompletion struct {
	TaskID      int64   `json:"task_id"`
	DoneCount   int     `json:"done_count"`
	TotalCount  int     `json:"total_count"`
	Completed   bool    `json:"completed"`
	CompletedAt *string `json:"completed_at"`
}

func nullStr(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	v := ns.String
	return &v
}

// nullStrNonEmpty treats empty strings from COALESCE as NULL for nullable dates.
func nullStrNonEmpty(ns sql.NullString) *string {
	if !ns.Valid || ns.String == "" {
		return nil
	}
	v := ns.String
	return &v
}

func strVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func dateVal(s string) *string {
	if s == "" {
		return nil
	}
	v := s
	return &v
}

func int64Val(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func strArg(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func likeEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(s) + "%"
}

// ---------------------------------------------------------------- users

const userCols = `id, username, COALESCE(email, ''), password_hash, timezone, is_admin, default_term_start, default_term_end, created_at, COALESCE(theme, '')`

func scanUser(row interface{ Scan(dest ...any) error }) (*User, error) {
	var u User
	var admin int
	var tstart, tend sql.NullString
	if err := row.Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.Timezone, &admin, &tstart, &tend, &u.CreatedAt, &u.Theme); err != nil {
		return nil, err
	}
	u.IsAdmin = admin != 0
	u.DefaultTermStart = nullStr(tstart)
	u.DefaultTermEnd = nullStr(tend)
	return &u, nil
}

func getUserByUsername(q interface {
	QueryRow(string, ...any) *sql.Row
}, username string) (*User, error) {
	u, err := scanUser(q.QueryRow(`SELECT `+userCols+` FROM users WHERE username = ? COLLATE NOCASE`, username))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

func getUserByID(q interface {
	QueryRow(string, ...any) *sql.Row
}, id int64) (*User, error) {
	u, err := scanUser(q.QueryRow(`SELECT `+userCols+` FROM users WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

func updateUserProfile(db *DB, userID int64, tz string, termStart, termEnd *string) error {
	_, err := db.write.Exec(`UPDATE users SET timezone = ?, default_term_start = ?, default_term_end = ? WHERE id = ?`,
		tz, strArg(termStart), strArg(termEnd), userID)
	return err
}

func updateUserTheme(db *DB, userID int64, themeJSON string) error {
	res, err := db.write.Exec(`UPDATE users SET theme = ? WHERE id = ?`, themeJSON, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------------------------------------------------------------- invites

func createInvite(db *DB, code string, createdBy *int64, maxUses int, expiresAt *string, now string) error {
	_, err := db.write.Exec(`INSERT INTO invite_codes(code, created_by, max_uses, used_count, expires_at, created_at)
		VALUES(?, ?, ?, 0, ?, ?)`, code, createdBy, maxUses, expiresAt, now)
	return err
}

func listInvites(db *DB) ([]InviteCode, error) {
	rows, err := db.read.Query(`SELECT id, code, created_by, max_uses, used_count, expires_at, created_at
		FROM invite_codes ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InviteCode
	for rows.Next() {
		var ic InviteCode
		var createdBy sql.NullInt64
		var expires sql.NullString
		if err := rows.Scan(&ic.ID, &ic.Code, &createdBy, &ic.MaxUses, &ic.UsedCount, &expires, &ic.CreatedAt); err != nil {
			return nil, err
		}
		if createdBy.Valid {
			v := createdBy.Int64
			ic.CreatedBy = &v
		}
		ic.ExpiresAt = nullStr(expires)
		out = append(out, ic)
	}
	return out, rows.Err()
}

func deleteInvite(db *DB, id int64) error {
	_, err := db.write.Exec(`DELETE FROM invite_codes WHERE id = ?`, id)
	return err
}

// ---------------------------------------------------------------- subjects

func scanSubjects(rows *sql.Rows) ([]Subject, error) {
	defer rows.Close()
	var out []Subject
	for rows.Next() {
		var s Subject
		var archived int
		if err := rows.Scan(&s.ID, &s.UserID, &s.Code, &s.Name, &s.Color, &archived, &s.CreatedAt); err != nil {
			return nil, err
		}
		s.IsArchived = archived != 0
		out = append(out, s)
	}
	return out, rows.Err()
}

func listSubjects(db *DB, userID int64) ([]Subject, error) {
	rows, err := db.read.Query(`SELECT id, user_id, code, name, color, is_archived, created_at
		FROM subjects WHERE user_id = ? ORDER BY is_archived ASC, code COLLATE NOCASE ASC, id ASC`, userID)
	if err != nil {
		return nil, err
	}
	return scanSubjects(rows)
}

func getSubject(db *DB, userID, id int64) (*Subject, error) {
	var s Subject
	var archived int
	err := db.read.QueryRow(`SELECT id, user_id, code, name, color, is_archived, created_at
		FROM subjects WHERE id = ? AND user_id = ?`, id, userID).
		Scan(&s.ID, &s.UserID, &s.Code, &s.Name, &s.Color, &archived, &s.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s.IsArchived = archived != 0
	return &s, nil
}

func createSubject(db *DB, userID int64, code, name, color, now string) (int64, error) {
	res, err := db.write.Exec(`INSERT INTO subjects(user_id, code, name, color, is_archived, created_at)
		VALUES(?, ?, ?, ?, 0, ?)`, userID, code, name, color, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func updateSubject(db *DB, userID, id int64, code, name, color string) error {
	res, err := db.write.Exec(`UPDATE subjects SET code = ?, name = ?, color = ? WHERE id = ? AND user_id = ?`,
		code, name, color, id, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func setSubjectArchived(db *DB, userID, id int64, archived bool) error {
	res, err := db.write.Exec(`UPDATE subjects SET is_archived = ? WHERE id = ? AND user_id = ?`, boolInt(archived), id, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func deleteSubject(db *DB, userID, id int64) error {
	res, err := db.write.Exec(`DELETE FROM subjects WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// validateSubjectIDs dedupes ids and verifies every one belongs to the user.
func validateSubjectIDs(db *DB, userID int64, ids []int64) ([]int64, error) {
	seen := map[int64]bool{}
	var out []int64
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		var n int
		if err := db.read.QueryRow(`SELECT COUNT(*) FROM subjects WHERE id = ? AND user_id = ?`, id, userID).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, fmt.Errorf("%w: subject", ErrBadInput)
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, nil
}

// ---------------------------------------------------------------- projects

func scanProject(row interface{ Scan(dest ...any) error }) (*Project, error) {
	var p Project
	var due sql.NullString
	var archived int
	if err := row.Scan(&p.ID, &p.UserID, &p.Title, &p.DescriptionMD, &due, &archived, &p.SortOrder, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return nil, err
	}
	p.DueDate = nullStr(due)
	p.IsArchived = archived != 0
	return &p, nil
}

const projectCols = `id, user_id, title, description_md, due_date, is_archived, sort_order, created_at, updated_at`

func getProject(db *DB, userID, id int64) (*Project, error) {
	p, err := scanProject(db.read.QueryRow(`SELECT `+projectCols+` FROM projects WHERE id = ? AND user_id = ?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

// listProjects returns the user's campaigns (optionally archived only or all when archived is nil).
func listProjects(db *DB, userID int64, archived *bool) ([]*Project, error) {
	q := `SELECT ` + projectCols + ` FROM projects WHERE user_id = ?`
	if archived != nil {
		q += ` AND is_archived = ` + strconv.Itoa(boolInt(*archived))
	}
	q += ` ORDER BY sort_order ASC, due_date ASC, id ASC`
	rows, err := db.read.Query(q, userID)
	if err != nil {
		return nil, err
	}
	var out []*Project
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, p := range out {
		subs, err := projectSubjects(db, userID, p.ID)
		if err != nil {
			return nil, err
		}
		p.Subjects = subs
		pct, total, cleared, err := projectProgress(db, userID, p.ID)
		if err != nil {
			return nil, err
		}
		p.Progress, p.TotalTasks, p.ClearedTasks = pct, total, cleared
	}
	return out, nil
}

func projectSubjects(db *DB, userID, projectID int64) ([]Subject, error) {
	rows, err := db.read.Query(`SELECT s.id, s.user_id, s.code, s.name, s.color, s.is_archived, s.created_at
		FROM project_subjects ps
		JOIN projects p ON p.id = ps.project_id
		JOIN subjects s ON s.id = ps.subject_id
		WHERE ps.project_id = ? AND p.user_id = ? AND s.user_id = ?
		ORDER BY s.code COLLATE NOCASE ASC, s.id ASC`, projectID, userID, userID)
	if err != nil {
		return nil, err
	}
	return scanSubjects(rows)
}

func setProjectSubjects(db *DB, userID, projectID int64, ids []int64) error {
	ids, err := validateSubjectIDs(db, userID, ids)
	if err != nil {
		return err
	}
	tx, err := db.write.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM project_subjects WHERE project_id IN (SELECT id FROM projects WHERE id = ? AND user_id = ?)`, projectID, userID); err != nil {
		return err
	}
	for _, sid := range ids {
		if _, err := tx.Exec(`INSERT INTO project_subjects(project_id, subject_id) VALUES(?, ?)`, projectID, sid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func createProject(db *DB, userID int64, title, desc string, dueDate *string, sortOrder int, subjectIDs []int64, now string) (int64, error) {
	ids, err := validateSubjectIDs(db, userID, subjectIDs)
	if err != nil {
		return 0, err
	}
	tx, err := db.write.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO projects(user_id, title, description_md, due_date, is_archived, sort_order, created_at, updated_at)
		VALUES(?, ?, ?, ?, 0, ?, ?, ?)`, userID, title, desc, strArg(dueDate), sortOrder, now, now)
	if err != nil {
		return 0, err
	}
	pid, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	for _, sid := range ids {
		if _, err := tx.Exec(`INSERT INTO project_subjects(project_id, subject_id) VALUES(?, ?)`, pid, sid); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return pid, nil
}

func updateProject(db *DB, userID, projectID int64, title, desc string, dueDate *string, sortOrder int, subjectIDs []int64, now string) error {
	ids, err := validateSubjectIDs(db, userID, subjectIDs)
	if err != nil {
		return err
	}
	tx, err := db.write.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE projects SET title = ?, description_md = ?, due_date = ?, sort_order = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`, title, desc, strArg(dueDate), sortOrder, now, projectID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(`DELETE FROM project_subjects WHERE project_id = ?`, projectID); err != nil {
		return err
	}
	for _, sid := range ids {
		if _, err := tx.Exec(`INSERT INTO project_subjects(project_id, subject_id) VALUES(?, ?)`, projectID, sid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func setProjectArchived(db *DB, userID, projectID int64, archived bool, now string) error {
	res, err := db.write.Exec(`UPDATE projects SET is_archived = ?, updated_at = ? WHERE id = ? AND user_id = ?`,
		boolInt(archived), now, projectID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func deleteProject(db *DB, userID, projectID int64) error {
	res, err := db.write.Exec(`DELETE FROM projects WHERE id = ? AND user_id = ?`, projectID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// projectProgress implements the campaign progress formula: average quest
// completion, where staged quests contribute done/total and 0-stage quests
// contribute 1 when cleared, 0 otherwise.
func projectProgress(db *DB, userID, projectID int64) (percent, total, cleared int, err error) {
	rows, err := db.read.Query(`SELECT
		CASE WHEN t.completed_at IS NOT NULL THEN 1 ELSE 0 END,
		(SELECT COUNT(*) FROM task_stages s WHERE s.task_id = t.id),
		(SELECT COUNT(*) FROM task_stages s WHERE s.task_id = t.id AND s.is_done = 1)
		FROM tasks t WHERE t.user_id = ? AND t.project_id = ?`, userID, projectID)
	if err != nil {
		return 0, 0, 0, err
	}
	defer rows.Close()
	sum := 0.0
	for rows.Next() {
		var isCleared, stTotal, stDone int
		if err := rows.Scan(&isCleared, &stTotal, &stDone); err != nil {
			return 0, 0, 0, err
		}
		total++
		if isCleared != 0 {
			cleared++
		}
		switch {
		case stTotal > 0:
			sum += float64(stDone) / float64(stTotal)
		case isCleared != 0:
			sum += 1
		}
	}
	if err := rows.Err(); err != nil {
		return 0, 0, 0, err
	}
	if total > 0 {
		percent = int(sum/float64(total)*100 + 0.5)
	}
	return percent, total, cleared, nil
}

// ---------------------------------------------------------------- tasks

const taskCols = `t.id, t.user_id, t.project_id, COALESCE(p.title, ''), t.title, t.description_md,
	COALESCE(t.scheduled_date, ''), COALESCE(t.due_date, ''), COALESCE(t.completed_at, ''),
	t.sort_order, t.created_at, t.updated_at,
	COALESCE(t.recurrence, 'none'), COALESCE(t.recurrence_days, ''), t.recurrence_end, t.recurrence_template_id`

const taskFrom = ` FROM tasks t LEFT JOIN projects p ON p.id = t.project_id AND p.user_id = t.user_id`

const overdueCond = `((t.due_date IS NOT NULL AND t.due_date <> '' AND t.due_date < ?) OR (t.scheduled_date IS NOT NULL AND t.scheduled_date <> '' AND t.scheduled_date < ?))`

const activeCond = `(t.completed_at IS NULL AND NOT ` + overdueCond + ` AND (t.scheduled_date = ? OR (t.scheduled_date IS NULL AND t.due_date = ?)))`

// Recurring templates live in tasks with recurrence <> 'none' and no
// recurrence_template_id; generated occurrences point at their template.
const excludeTemplatesCond = `(t.recurrence = 'none' OR t.recurrence_template_id IS NOT NULL)`

func scanTask(row interface{ Scan(dest ...any) error }) (*TaskView, error) {
	v := &TaskView{}
	var projectID, templateID sql.NullInt64
	var sched, due, completed, recurrenceEnd sql.NullString
	if err := row.Scan(&v.ID, &v.UserID, &projectID, &v.ProjectTitle, &v.Title, &v.DescriptionMD,
		&sched, &due, &completed, &v.SortOrder, &v.CreatedAt, &v.UpdatedAt,
		&v.Recurrence, &v.RecurrenceDays, &recurrenceEnd, &templateID); err != nil {
		return nil, err
	}
	if projectID.Valid {
		id := projectID.Int64
		v.ProjectID = &id
	}
	if templateID.Valid {
		id := templateID.Int64
		v.RecurrenceTemplateID = &id
	}
	if v.Recurrence == "" {
		v.Recurrence = "none"
	}
	v.ScheduledDate = nullStrNonEmpty(sched)
	v.DueDate = nullStrNonEmpty(due)
	v.CompletedAt = nullStrNonEmpty(completed)
	v.RecurrenceEnd = nullStrNonEmpty(recurrenceEnd)
	return v, nil
}

// queryTasks runs a user-scoped task query and hydrates subjects, stages and
// labels. Recurring templates are excluded; generated occurrences are included.
func queryTasks(db *DB, user *User, now time.Time, where string, args []any, order string, limit int) ([]*TaskView, error) {
	return queryTasksOpts(db, user, now, where, args, order, limit, false)
}

// queryTasksWithTemplates includes recurring template rows as well.
func queryTasksWithTemplates(db *DB, user *User, now time.Time, where string, args []any, order string, limit int) ([]*TaskView, error) {
	return queryTasksOpts(db, user, now, where, args, order, limit, true)
}

func queryTasksOpts(db *DB, user *User, now time.Time, where string, args []any, order string, limit int, includeTemplates bool) ([]*TaskView, error) {
	q := `SELECT ` + taskCols + taskFrom + ` WHERE t.user_id = ?`
	params := []any{user.ID}
	if !includeTemplates {
		q += ` AND ` + excludeTemplatesCond
	}
	if where != "" {
		q += ` AND (` + where + `)`
		params = append(params, args...)
	}
	if order != "" {
		q += ` ORDER BY ` + order
	}
	if limit > 0 {
		q += ` LIMIT ` + strconv.Itoa(limit)
	}
	rows, err := db.read.Query(q, params...)
	if err != nil {
		return nil, err
	}
	var views []*TaskView
	for rows.Next() {
		v, err := scanTask(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		views = append(views, v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := hydrateTasks(db, user, views, now); err != nil {
		return nil, err
	}
	return views, nil
}

// hydrateTasks fills subjects (direct + inherited), stages, counts and labels for views.
func hydrateTasks(db *DB, user *User, views []*TaskView, now time.Time) error {
	day := dayInfoAt(now, user.Timezone)
	return hydrateTasksAt(db, user, views, day.Today, day.Loc)
}

func hydrateTasksAt(db *DB, user *User, views []*TaskView, today string, loc *time.Location) error {
	if len(views) == 0 {
		return nil
	}
	byID := make(map[int64]*TaskView, len(views))
	projectIDs := map[int64]bool{}
	for _, v := range views {
		byID[v.ID] = v
		if v.ProjectID != nil {
			projectIDs[*v.ProjectID] = true
		}
	}
	// Direct task subjects.
	rows, err := db.read.Query(`SELECT ts.task_id, s.id, s.user_id, s.code, s.name, s.color, s.is_archived, s.created_at
		FROM task_subjects ts
		JOIN tasks t ON t.id = ts.task_id
		JOIN subjects s ON s.id = ts.subject_id AND s.user_id = t.user_id
		WHERE t.user_id = ?
		ORDER BY s.code COLLATE NOCASE ASC, s.id ASC`, user.ID)
	if err != nil {
		return err
	}
	direct := map[int64][]Subject{}
	for rows.Next() {
		var taskID int64
		var s Subject
		var archived int
		if err := rows.Scan(&taskID, &s.ID, &s.UserID, &s.Code, &s.Name, &s.Color, &archived, &s.CreatedAt); err != nil {
			rows.Close()
			return err
		}
		s.IsArchived = archived != 0
		direct[taskID] = append(direct[taskID], s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	// Project subjects for inheritance.
	inherited := map[int64][]Subject{}
	if len(projectIDs) > 0 {
		rows, err := db.read.Query(`SELECT ps.project_id, s.id, s.user_id, s.code, s.name, s.color, s.is_archived, s.created_at
			FROM project_subjects ps
			JOIN projects p ON p.id = ps.project_id
			JOIN subjects s ON s.id = ps.subject_id AND s.user_id = p.user_id
			WHERE p.user_id = ?
			ORDER BY s.code COLLATE NOCASE ASC, s.id ASC`, user.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var projectID int64
			var s Subject
			var archived int
			if err := rows.Scan(&projectID, &s.ID, &s.UserID, &s.Code, &s.Name, &s.Color, &archived, &s.CreatedAt); err != nil {
				rows.Close()
				return err
			}
			if !projectIDs[projectID] {
				continue
			}
			inherited[projectID] = append(inherited[projectID], s)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}

	// Stages.
	rows, err = db.read.Query(`SELECT s.id, s.task_id, s.title, s.is_done, s.sort_order
		FROM task_stages s JOIN tasks t ON t.id = s.task_id
		WHERE t.user_id = ? ORDER BY s.sort_order ASC, s.id ASC`, user.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var st Stage
		var done int
		if err := rows.Scan(&st.ID, &st.TaskID, &st.Title, &done, &st.SortOrder); err != nil {
			rows.Close()
			return err
		}
		st.IsDone = done != 0
		if v := byID[st.TaskID]; v != nil {
			v.Stages = append(v.Stages, st)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	for _, v := range views {
		v.Direct = direct[v.ID]
		directSet := map[int64]bool{}
		for _, s := range v.Direct {
			directSet[s.ID] = true
		}
		if v.ProjectID != nil {
			for _, s := range inherited[*v.ProjectID] {
				if !directSet[s.ID] {
					v.Inherited = append(v.Inherited, s)
				}
			}
		}
		v.Total = len(v.Stages)
		v.Done = 0
		for _, st := range v.Stages {
			if st.IsDone {
				v.Done++
			}
		}
		if v.Total > 0 {
			v.Percent = v.Done * 100 / v.Total
		} else if v.CompletedAt != nil {
			v.Percent = 100
		}
		v.DueHint = dueLabel(strVal(v.DueDate), today)
		if v.CompletedAt == nil {
			if v.DueDate != nil && *v.DueDate < today {
				v.Overdue = true
				v.OverdueLabel = "Due " + itoa(daysBetween(today, *v.DueDate)) + "d ago"
			} else if v.ScheduledDate != nil && *v.ScheduledDate < today {
				v.Overdue = true
				v.OverdueLabel = "Missed " + friendlyDay(*v.ScheduledDate)
			}
		}
		if v.CompletedAt != nil {
			if t, err := time.Parse(stampLayout, *v.CompletedAt); err == nil {
				v.CompletedHint = "Cleared " + t.In(loc).Format("15:04")
			} else {
				v.CompletedHint = "Cleared"
			}
		}
		v.IsTemplate = v.Recurrence != "none" && v.RecurrenceTemplateID == nil
		if v.Recurrence != "none" {
			v.RepeatLabel = repeatLabel(v.Recurrence, v.RecurrenceDays)
		}
	}
	return nil
}

// repeatLabel builds the short "repeats" hint shown on cards and editors.
func repeatLabel(recurrence, days string) string {
	var labels []string
	for _, tok := range strings.Split(days, ",") {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		if lbl, ok := weekdayLabels[tok]; ok {
			labels = append(labels, lbl)
		}
	}
	if recurrence == "daily" && len(labels) == 7 {
		return "Every day"
	}
	if len(labels) == 0 {
		return "Every day"
	}
	switch recurrence {
	case "daily":
		return "Daily · " + strings.Join(labels, ", ")
	case "weekly":
		return "Weekly · " + strings.Join(labels, ", ")
	}
	return ""
}

func dayInList(days, token string) bool {
	for _, d := range strings.Split(days, ",") {
		if strings.TrimSpace(d) == token {
			return true
		}
	}
	return false
}

func getTaskView(db *DB, user *User, taskID int64, now time.Time) (*TaskView, error) {
	views, err := queryTasksWithTemplates(db, user, now, `t.id = ?`, []any{taskID}, ``, 1)
	if err != nil {
		return nil, err
	}
	if len(views) == 0 {
		return nil, ErrNotFound
	}
	return views[0], nil
}

// listRecurringTemplates returns the user's repeating quest definitions.
func listRecurringTemplates(db *DB, user *User, now time.Time, projectID *int64) ([]*TaskView, error) {
	where := `t.recurrence <> 'none' AND t.recurrence_template_id IS NULL`
	var args []any
	if projectID != nil {
		where += ` AND t.project_id = ?`
		args = append(args, *projectID)
	}
	return queryTasksWithTemplates(db, user, now, where, args, `t.sort_order ASC, t.id ASC`, 0)
}

// boardBuckets returns the five Quest Board lists using the user's local today.
func boardBuckets(db *DB, user *User, now time.Time) (overdue, active, cleared, upcoming []*TaskView, day DayInfo, err error) {
	day = dayInfoAt(now, user.Timezone)
	today := day.Today

	overdue, err = queryTasks(db, user, now,
		`t.completed_at IS NULL AND `+overdueCond,
		[]any{today, today},
		`(t.due_date IS NULL) ASC, t.due_date ASC, t.scheduled_date ASC, t.sort_order ASC, t.id ASC`, 0)
	if err != nil {
		return
	}

	active, err = queryTasks(db, user, now, activeCond, []any{today, today, today, today},
		`(t.due_date IS NULL) ASC, t.due_date ASC, t.sort_order ASC, t.id ASC`, 0)
	if err != nil {
		return
	}

	cleared, err = queryTasks(db, user, now,
		`t.completed_at IS NOT NULL AND t.completed_at >= ? AND t.completed_at < ?`,
		[]any{day.StartUTC, day.EndUTC},
		`t.completed_at DESC, t.id DESC`, 0)
	if err != nil {
		return
	}

	windowEnd := addDays(today, 14)
	upcoming, err = queryTasks(db, user, now,
		`t.completed_at IS NULL AND NOT `+overdueCond+` AND (
			(t.scheduled_date IS NOT NULL AND t.scheduled_date > ? AND t.scheduled_date <= ?) OR
			(t.scheduled_date IS NULL AND t.due_date IS NOT NULL AND t.due_date > ? AND t.due_date <= ?)
		)`,
		[]any{today, today, today, windowEnd, today, windowEnd},
		`(t.due_date IS NULL) ASC, t.due_date ASC, t.sort_order ASC, t.id ASC`, 15)
	return
}

func createTask(db *DB, userID int64, in TaskInput, now string) (int64, error) {
	ids, err := validateSubjectIDs(db, userID, in.SubjectIDs)
	if err != nil {
		return 0, err
	}
	if in.ProjectID != nil {
		var n int
		if err := db.read.QueryRow(`SELECT COUNT(*) FROM projects WHERE id = ? AND user_id = ?`, *in.ProjectID, userID).Scan(&n); err != nil {
			return 0, err
		}
		if n == 0 {
			return 0, fmt.Errorf("%w: project", ErrBadInput)
		}
	}
	tx, err := db.write.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	recurrence := in.Recurrence
	if recurrence == "" {
		recurrence = "none"
	}
	res, err := tx.Exec(`INSERT INTO tasks(user_id, project_id, title, description_md, scheduled_date, due_date, completed_at, sort_order, created_at, updated_at, recurrence, recurrence_days, recurrence_end)
		VALUES(?, ?, ?, ?, ?, ?, NULL, ?, ?, ?, ?, ?, ?)`,
		userID, int64Val(in.ProjectID), in.Title, in.DescriptionMD, strArg(in.ScheduledDate), strArg(in.DueDate), in.SortOrder, now, now,
		recurrence, in.RecurrenceDays, strArg(in.RecurrenceEnd))
	if err != nil {
		return 0, err
	}
	taskID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	for _, sid := range ids {
		if _, err := tx.Exec(`INSERT INTO task_subjects(task_id, subject_id) VALUES(?, ?)`, taskID, sid); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return taskID, nil
}

func updateTask(db *DB, userID, taskID int64, in TaskInput, now string) error {
	ids, err := validateSubjectIDs(db, userID, in.SubjectIDs)
	if err != nil {
		return err
	}
	if in.ProjectID != nil {
		var n int
		if err := db.read.QueryRow(`SELECT COUNT(*) FROM projects WHERE id = ? AND user_id = ?`, *in.ProjectID, userID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: project", ErrBadInput)
		}
	}
	tx, err := db.write.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	recurrence := in.Recurrence
	if recurrence == "" {
		recurrence = "none"
	}
	res, err := tx.Exec(`UPDATE tasks SET project_id = ?, title = ?, description_md = ?, scheduled_date = ?, due_date = ?, sort_order = ?, updated_at = ?,
		recurrence = ?, recurrence_days = ?, recurrence_end = ?
		WHERE id = ? AND user_id = ?`,
		int64Val(in.ProjectID), in.Title, in.DescriptionMD, strArg(in.ScheduledDate), strArg(in.DueDate), in.SortOrder, now,
		recurrence, in.RecurrenceDays, strArg(in.RecurrenceEnd), taskID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(`DELETE FROM task_subjects WHERE task_id = ?`, taskID); err != nil {
		return err
	}
	for _, sid := range ids {
		if _, err := tx.Exec(`INSERT INTO task_subjects(task_id, subject_id) VALUES(?, ?)`, taskID, sid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func deleteTask(db *DB, userID, taskID int64) error {
	res, err := db.write.Exec(`DELETE FROM tasks WHERE id = ? AND user_id = ?`, taskID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func rescheduleTask(db *DB, userID, taskID int64, scheduledDate string, now string) error {
	tx, err := db.write.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM tasks WHERE id = ? AND user_id = ?`, taskID, userID).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(`UPDATE tasks SET scheduled_date = ?, updated_at = ? WHERE id = ? AND user_id = ?`,
		scheduledDate, now, taskID, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// setTaskCompleted explicitly sets completed state for 0-objective quests.
func setTaskCompleted(db *DB, userID, taskID int64, completed bool, now string) (TaskCompletion, error) {
	tx, err := db.write.Begin()
	if err != nil {
		return TaskCompletion{}, err
	}
	defer tx.Rollback()
	var cur sql.NullString
	var stageCount int
	var recurrence string
	var templateID sql.NullInt64
	err = tx.QueryRow(`SELECT t.completed_at,
		(SELECT COUNT(*) FROM task_stages s WHERE s.task_id = t.id),
		COALESCE(t.recurrence, 'none'), t.recurrence_template_id
		FROM tasks t WHERE t.id = ? AND t.user_id = ?`, taskID, userID).Scan(&cur, &stageCount, &recurrence, &templateID)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskCompletion{}, ErrNotFound
	}
	if err != nil {
		return TaskCompletion{}, err
	}
	if recurrence != "none" && !templateID.Valid {
		return TaskCompletion{}, ErrTemplate
	}
	if stageCount > 0 {
		return TaskCompletion{}, ErrHasStages
	}
	var newVal sql.NullString
	if completed {
		if cur.Valid {
			newVal = cur
		} else {
			newVal = sql.NullString{String: now, Valid: true}
		}
	}
	if _, err := tx.Exec(`UPDATE tasks SET completed_at = ?, updated_at = ? WHERE id = ? AND user_id = ?`,
		strArg(nullStr(newVal)), now, taskID, userID); err != nil {
		return TaskCompletion{}, err
	}
	if err := tx.Commit(); err != nil {
		return TaskCompletion{}, err
	}
	at := nullStr(newVal)
	return TaskCompletion{TaskID: taskID, DoneCount: 0, TotalCount: 0, Completed: at != nil, CompletedAt: at}, nil
}

// ---------------------------------------------------------------- stages

// recalcTaskCompletion recomputes completion from stage counts inside tx.
// A quest with 1+ stages is cleared exactly when all are done; deleting the
// last stage keeps the current state.
func recalcTaskCompletion(tx *sql.Tx, taskID int64, now string) (done, total int, completedAt *string, err error) {
	if err = tx.QueryRow(`SELECT COUNT(*), COALESCE(SUM(is_done), 0) FROM task_stages WHERE task_id = ?`, taskID).Scan(&total, &done); err != nil {
		return
	}
	var cur sql.NullString
	var recurrence string
	var templateID sql.NullInt64
	if err = tx.QueryRow(`SELECT completed_at, COALESCE(recurrence, 'none'), recurrence_template_id FROM tasks WHERE id = ?`, taskID).Scan(&cur, &recurrence, &templateID); err != nil {
		return
	}
	if recurrence != "none" && !templateID.Valid {
		// Repeating quest templates never complete directly; their daily
		// occurrences do.
		completedAt = nil
		return
	}
	switch {
	case total == 0:
		// No objectives remain; leave completion untouched.
	case done == total:
		if !cur.Valid {
			if _, err = tx.Exec(`UPDATE tasks SET completed_at = ?, updated_at = ? WHERE id = ?`, now, now, taskID); err != nil {
				return
			}
			cur = sql.NullString{String: now, Valid: true}
		} else {
			if _, err = tx.Exec(`UPDATE tasks SET updated_at = ? WHERE id = ?`, now, taskID); err != nil {
				return
			}
		}
	default:
		if _, err = tx.Exec(`UPDATE tasks SET completed_at = NULL, updated_at = ? WHERE id = ?`, now, taskID); err != nil {
			return
		}
		cur = sql.NullString{}
	}
	completedAt = nullStr(cur)
	return
}

func setStageDone(db *DB, userID, stageID int64, isDone bool, now string) (TaskCompletion, error) {
	tx, err := db.write.Begin()
	if err != nil {
		return TaskCompletion{}, err
	}
	defer tx.Rollback()
	var taskID int64
	var recurrence string
	var templateID sql.NullInt64
	err = tx.QueryRow(`SELECT s.task_id, COALESCE(t.recurrence, 'none'), t.recurrence_template_id
		FROM task_stages s JOIN tasks t ON t.id = s.task_id
		WHERE s.id = ? AND t.user_id = ?`, stageID, userID).Scan(&taskID, &recurrence, &templateID)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskCompletion{}, ErrNotFound
	}
	if err != nil {
		return TaskCompletion{}, err
	}
	if recurrence != "none" && !templateID.Valid {
		return TaskCompletion{}, ErrTemplate
	}
	if _, err := tx.Exec(`UPDATE task_stages SET is_done = ? WHERE id = ?`, boolInt(isDone), stageID); err != nil {
		return TaskCompletion{}, err
	}
	done, total, completedAt, err := recalcTaskCompletion(tx, taskID, now)
	if err != nil {
		return TaskCompletion{}, err
	}
	if err := tx.Commit(); err != nil {
		return TaskCompletion{}, err
	}
	return TaskCompletion{TaskID: taskID, DoneCount: done, TotalCount: total, Completed: completedAt != nil, CompletedAt: completedAt}, nil
}

func addStage(db *DB, userID, taskID int64, title, now string) (int64, TaskCompletion, error) {
	tx, err := db.write.Begin()
	if err != nil {
		return 0, TaskCompletion{}, err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM tasks WHERE id = ? AND user_id = ?`, taskID, userID).Scan(&exists); err != nil {
		return 0, TaskCompletion{}, err
	}
	if exists == 0 {
		return 0, TaskCompletion{}, ErrNotFound
	}
	var next int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(sort_order) + 1, 0) FROM task_stages WHERE task_id = ?`, taskID).Scan(&next); err != nil {
		return 0, TaskCompletion{}, err
	}
	res, err := tx.Exec(`INSERT INTO task_stages(task_id, title, is_done, sort_order) VALUES(?, ?, 0, ?)`, taskID, title, next)
	if err != nil {
		return 0, TaskCompletion{}, err
	}
	stageID, err := res.LastInsertId()
	if err != nil {
		return 0, TaskCompletion{}, err
	}
	done, total, completedAt, err := recalcTaskCompletion(tx, taskID, now)
	if err != nil {
		return 0, TaskCompletion{}, err
	}
	if err := tx.Commit(); err != nil {
		return 0, TaskCompletion{}, err
	}
	return stageID, TaskCompletion{TaskID: taskID, DoneCount: done, TotalCount: total, Completed: completedAt != nil, CompletedAt: completedAt}, nil
}

func deleteStage(db *DB, userID, stageID int64, now string) (TaskCompletion, error) {
	tx, err := db.write.Begin()
	if err != nil {
		return TaskCompletion{}, err
	}
	defer tx.Rollback()
	var taskID int64
	err = tx.QueryRow(`SELECT s.task_id FROM task_stages s JOIN tasks t ON t.id = s.task_id
		WHERE s.id = ? AND t.user_id = ?`, stageID, userID).Scan(&taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskCompletion{}, ErrNotFound
	}
	if err != nil {
		return TaskCompletion{}, err
	}
	if _, err := tx.Exec(`DELETE FROM task_stages WHERE id = ?`, stageID); err != nil {
		return TaskCompletion{}, err
	}
	done, total, completedAt, err := recalcTaskCompletion(tx, taskID, now)
	if err != nil {
		return TaskCompletion{}, err
	}
	if err := tx.Commit(); err != nil {
		return TaskCompletion{}, err
	}
	return TaskCompletion{TaskID: taskID, DoneCount: done, TotalCount: total, Completed: completedAt != nil, CompletedAt: completedAt}, nil
}

// ---------------------------------------------------------------- recurring quests

// ensureRecurringOccurrences creates today's occurrence for every repeating
// template of the user that is active today. It is idempotent (enforced by a
// unique index on template + date) and is only called from mutations (saving a
// template, login) or the background ticker, never from a GET handler.
func ensureRecurringOccurrences(db *DB, user *User, now time.Time) error {
	day := dayInfoAt(now, user.Timezone)
	today := day.Today
	todayToken := weekdayToken(parseDay(today).Weekday())
	nowStr := utcStamp(now)

	tx, err := db.write.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	type templateRow struct {
		id         int64
		projectID  sql.NullInt64
		title      string
		desc       string
		start      string
		recurrence string
		days       string
		end        string
		sortOrder  int
	}
	rows, err := tx.Query(`SELECT id, project_id, title, description_md, COALESCE(scheduled_date, ''),
		COALESCE(recurrence, 'none'), COALESCE(recurrence_days, ''), COALESCE(recurrence_end, ''), sort_order
		FROM tasks WHERE user_id = ? AND recurrence <> 'none' AND recurrence_template_id IS NULL`, user.ID)
	if err != nil {
		return err
	}
	var templates []templateRow
	for rows.Next() {
		var t templateRow
		if err := rows.Scan(&t.id, &t.projectID, &t.title, &t.desc, &t.start, &t.recurrence, &t.days, &t.end, &t.sortOrder); err != nil {
			rows.Close()
			return err
		}
		templates = append(templates, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	for _, t := range templates {
		if t.recurrence != "daily" && t.recurrence != "weekly" {
			continue
		}
		start := t.start
		if !validDay(start) {
			start = today
		}
		if today < start {
			continue
		}
		if t.end != "" && validDay(t.end) && today > t.end {
			continue
		}
		// Daily templates with an empty day list default to every day.
		if t.days != "" && !dayInList(t.days, todayToken) {
			continue
		}
		if t.days == "" && t.recurrence == "weekly" {
			continue
		}
		var exists int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM tasks WHERE user_id = ? AND recurrence_template_id = ? AND scheduled_date = ?`,
			user.ID, t.id, today).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		var projectArg any
		if t.projectID.Valid {
			projectArg = t.projectID.Int64
		}
		var endArg any
		if t.end != "" {
			endArg = t.end
		}
		res, err := tx.Exec(`INSERT INTO tasks(user_id, project_id, title, description_md, scheduled_date, due_date, completed_at,
			sort_order, created_at, updated_at, recurrence, recurrence_days, recurrence_end, recurrence_template_id)
			VALUES(?, ?, ?, ?, ?, ?, NULL, ?, ?, ?, ?, ?, ?, ?)`,
			user.ID, projectArg, t.title, t.desc, today, today, t.sortOrder, nowStr, nowStr,
			t.recurrence, t.days, endArg, t.id)
		if err != nil {
			return err
		}
		occID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO task_subjects(task_id, subject_id)
			SELECT ?, subject_id FROM task_subjects WHERE task_id = ?`, occID, t.id); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO task_stages(task_id, title, is_done, sort_order)
			SELECT ?, title, 0, sort_order FROM task_stages WHERE task_id = ? ORDER BY sort_order, id`, occID, t.id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// refreshRecurringOccurrences re-syncs generated occurrences after a task is
// created or edited. When the task is a repeating template, today's (and any
// later) incomplete occurrences are rebuilt from the updated definition while
// completed history stays untouched. Switching a template back to "none"
// removes its incomplete occurrences.
func refreshRecurringOccurrences(db *DB, user *User, taskID int64, now time.Time) error {
	day := dayInfoAt(now, user.Timezone)
	today := day.Today
	tx, err := db.write.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var recurrence string
	var templateID sql.NullInt64
	err = tx.QueryRow(`SELECT COALESCE(recurrence, 'none'), recurrence_template_id FROM tasks WHERE id = ? AND user_id = ?`, taskID, user.ID).
		Scan(&recurrence, &templateID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if templateID.Valid {
		// Editing a single occurrence never rewrites the series.
		return nil
	}
	if recurrence == "none" {
		_, err = tx.Exec(`DELETE FROM tasks WHERE user_id = ? AND recurrence_template_id = ? AND completed_at IS NULL`, user.ID, taskID)
	} else {
		_, err = tx.Exec(`DELETE FROM tasks WHERE user_id = ? AND recurrence_template_id = ? AND completed_at IS NULL AND scheduled_date >= ?`,
			user.ID, taskID, today)
	}
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if recurrence == "none" {
		return nil
	}
	return ensureRecurringOccurrences(db, user, now)
}

// ensureAllRecurringOccurrences runs the generator for every user; used at
// startup and by the periodic background ticker.
func ensureAllRecurringOccurrences(db *DB, now time.Time) error {
	rows, err := db.read.Query(`SELECT id FROM users`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var firstErr error
	for _, id := range ids {
		u, err := getUserByID(db.read, id)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if err := ensureRecurringOccurrences(db, u, now); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// ---------------------------------------------------------------- schedule

const blockCols = `b.id, b.user_id, b.subject_id, b.title, b.days_of_week, b.start_time, b.end_time,
	b.location, b.notes, b.term_start, b.term_end, b.sequence, b.created_at, b.updated_at,
	COALESCE(s.code, ''), COALESCE(s.color, '')`

func scanBlock(row interface{ Scan(dest ...any) error }) (*ScheduleBlock, error) {
	var b ScheduleBlock
	var sid sql.NullInt64
	if err := row.Scan(&b.ID, &b.UserID, &sid, &b.Title, &b.DaysOfWeek, &b.StartTime, &b.EndTime,
		&b.Location, &b.Notes, &b.TermStart, &b.TermEnd, &b.Sequence, &b.CreatedAt, &b.UpdatedAt,
		&b.SubjectCode, &b.SubjectColor); err != nil {
		return nil, err
	}
	if sid.Valid {
		v := sid.Int64
		b.SubjectID = &v
	}
	return &b, nil
}

func listScheduleBlocks(db *DB, userID int64) ([]ScheduleBlock, error) {
	rows, err := db.read.Query(`SELECT `+blockCols+` FROM schedule_blocks b
		LEFT JOIN subjects s ON s.id = b.subject_id AND s.user_id = b.user_id
		WHERE b.user_id = ? ORDER BY b.start_time ASC, b.id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ScheduleBlock
	for rows.Next() {
		b, err := scanBlock(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

type BlockInput struct {
	ID         int64
	SubjectID  *int64
	Title      string
	DaysOfWeek string
	StartTime  string
	EndTime    string
	Location   string
	Notes      string
	TermStart  string
	TermEnd    string
}

func createBlock(db *DB, userID int64, in BlockInput, now string) (int64, error) {
	res, err := db.write.Exec(`INSERT INTO schedule_blocks(user_id, subject_id, title, days_of_week, start_time, end_time,
		location, notes, term_start, term_end, sequence, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
		userID, int64Val(in.SubjectID), in.Title, in.DaysOfWeek, in.StartTime, in.EndTime,
		in.Location, in.Notes, in.TermStart, in.TermEnd, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func updateBlock(db *DB, userID int64, in BlockInput, now string) error {
	res, err := db.write.Exec(`UPDATE schedule_blocks SET subject_id = ?, title = ?, days_of_week = ?, start_time = ?, end_time = ?,
		location = ?, notes = ?, term_start = ?, term_end = ?, sequence = sequence + 1, updated_at = ?
		WHERE id = ? AND user_id = ?`,
		int64Val(in.SubjectID), in.Title, in.DaysOfWeek, in.StartTime, in.EndTime,
		in.Location, in.Notes, in.TermStart, in.TermEnd, now, in.ID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func deleteBlock(db *DB, userID, id int64) error {
	res, err := db.write.Exec(`DELETE FROM schedule_blocks WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
