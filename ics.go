package main

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	ics "github.com/arran4/golang-ical"
)

// icsEscape escapes RFC 5545 TEXT values (backslash, semicolon, comma, newline).
func icsEscape(s string) string {
	r := strings.NewReplacer(
		`\`, `\\`,
		`;`, `\;`,
		`,`, `\,`,
		"\r\n", `\n`,
		"\n", `\n`,
		"\r", `\n`,
	)
	return r.Replace(s)
}

func icsUTC(t time.Time) string {
	return t.UTC().Format("20060102T150405Z")
}

// snapForward finds the first date on or after termStart whose weekday is in
// daysOfWeek (comma-separated RFC 5545 tokens), evaluated in loc.
func snapForward(termStart, daysOfWeek string, loc *time.Location) (string, bool) {
	start, err := time.ParseInLocation(dateLayout, termStart, loc)
	if err != nil {
		return "", false
	}
	allowed := map[string]bool{}
	for _, tok := range strings.Split(daysOfWeek, ",") {
		allowed[strings.TrimSpace(tok)] = true
	}
	for i := 0; i < 7; i++ {
		d := start.AddDate(0, 0, i)
		if allowed[weekdayToken(d.Weekday())] {
			return d.Format(dateLayout), true
		}
	}
	return "", false
}

func normalizedTZ(tz string) (string, *time.Location) {
	tz = strings.TrimSpace(tz)
	if validTimezone(tz) {
		return tz, loadUserLocation(tz)
	}
	return "UTC", time.UTC
}

func blockSummaryLine(b ScheduleBlock) string {
	if b.SubjectCode != "" {
		return "[" + b.SubjectCode + "] " + b.Title
	}
	return b.Title
}

// buildScheduleICS renders the user's recurring class blocks. It deliberately
// omits VALARM, COLOR and CATEGORIES.
func buildScheduleICS(u *User, blocks []ScheduleBlock, now time.Time) string {
	tz, loc := normalizedTZ(u.Timezone)
	cal := ics.NewCalendar()
	cal.SetProductId("-//QuestLog//QuestLog Classes//EN")
	cal.SetXWRCalName("QuestLog Classes")
	cal.SetName("QuestLog Classes")
	cal.SetXWRTimezone(tz)

	for _, b := range blocks {
		firstDay, ok := snapForward(b.TermStart, b.DaysOfWeek, loc)
		if !ok || firstDay > b.TermEnd {
			continue
		}
		startT, err := time.ParseInLocation("2006-01-02 15:04", firstDay+" "+b.StartTime, loc)
		if err != nil {
			continue
		}
		endT, err := time.ParseInLocation("2006-01-02 15:04", firstDay+" "+b.EndTime, loc)
		if err != nil {
			continue
		}
		te, err := time.ParseInLocation(dateLayout, b.TermEnd, loc)
		if err != nil {
			continue
		}
		until := time.Date(te.Year(), te.Month(), te.Day(), 23, 59, 59, 0, loc)

		ev := cal.AddEvent(fmt.Sprintf("block-%d-u%d@questlog", b.ID, u.ID))
		ev.SetSummary(blockSummaryLine(b))
		ev.SetProperty(ics.ComponentPropertyDtStart, startT.Format("20060102T150405"), ics.WithTZID(tz))
		ev.SetProperty(ics.ComponentPropertyDtEnd, endT.Format("20060102T150405"), ics.WithTZID(tz))
		ev.AddRrule(fmt.Sprintf("FREQ=WEEKLY;BYDAY=%s;UNTIL=%s", b.DaysOfWeek, icsUTC(until)))
		ev.SetSequence(b.Sequence)
		dtstamp := now.UTC()
		if t, err := time.Parse(stampLayout, b.UpdatedAt); err == nil {
			dtstamp = t
		}
		ev.SetDtStampTime(dtstamp)
		if b.Location != "" {
			ev.SetLocation(b.Location)
		}
		if b.Notes != "" {
			ev.SetDescription(b.Notes)
		}
	}
	return cal.Serialize(ics.WithNewLineWindows)
}

// effectiveSubjectsForICS returns direct followed by inherited subjects.
func effectiveSubjectsForICS(v *TaskView) []Subject {
	out := make([]Subject, 0, len(v.Direct)+len(v.Inherited))
	out = append(out, v.Direct...)
	out = append(out, v.Inherited...)
	return out
}

// buildDeadlinesICS renders all-day events for incomplete quests with due dates.
func buildDeadlinesICS(u *User, tasks []*TaskView, now time.Time) string {
	tz, _ := normalizedTZ(u.Timezone)
	cal := ics.NewCalendar()
	cal.SetProductId("-//QuestLog//QuestLog Deadlines//EN")
	cal.SetXWRCalName("QuestLog Deadlines")
	cal.SetName("QuestLog Deadlines")
	cal.SetXWRTimezone(tz)

	for _, t := range tasks {
		if t.CompletedAt != nil || t.DueDate == nil {
			continue
		}
		due, err := time.Parse(dateLayout, *t.DueDate)
		if err != nil {
			continue
		}
		subjects := effectiveSubjectsForICS(t)
		summary := t.Title
		if len(subjects) > 0 && subjects[0].Code != "" {
			summary = "[" + subjects[0].Code + "] " + t.Title
		}
		var codes []string
		for _, s := range subjects {
			if s.Code != "" {
				codes = append(codes, s.Code)
			}
		}
		var desc []string
		if len(codes) > 0 {
			desc = append(desc, "Guilds: "+strings.Join(codes, ", "))
		}
		if t.ProjectTitle != "" {
			desc = append(desc, "Campaign: "+t.ProjectTitle)
		}
		desc = append(desc, fmt.Sprintf("Progress: %d/%d objectives", t.Done, t.Total))

		ev := cal.AddEvent(fmt.Sprintf("task-%d-u%d@questlog", t.ID, u.ID))
		ev.SetSummary(summary)
		ev.SetAllDayStartAt(due)
		ev.SetAllDayEndAt(due.AddDate(0, 0, 1))
		ev.SetDescription(strings.Join(desc, "\n"))
		dtstamp := now.UTC()
		if parsed, err := time.Parse(stampLayout, t.UpdatedAt); err == nil {
			dtstamp = parsed
		}
		ev.SetDtStampTime(dtstamp)
	}
	return cal.Serialize(ics.WithNewLineWindows)
}

func writeICS(w http.ResponseWriter, filename, body string) {
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

func (a *App) handleExportSchedule(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	blocks, err := listScheduleBlocks(a.db, u.ID)
	if err != nil {
		a.logger.Printf("export schedule: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not export the timetable.")
		return
	}
	writeICS(w, "questlog-schedule.ics", buildScheduleICS(u, blocks, a.now()))
}

func (a *App) handleExportDeadlines(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	now := a.now()
	tasks, err := queryTasks(a.db, u, now,
		`t.completed_at IS NULL AND t.due_date IS NOT NULL AND t.due_date <> ''`,
		nil, `t.due_date ASC, t.sort_order ASC, t.id ASC`, 0)
	if err != nil {
		a.logger.Printf("export deadlines: %v", err)
		a.renderError(w, r, http.StatusInternalServerError, "Could not export deadlines.")
		return
	}
	writeICS(w, "questlog-deadlines.ics", buildDeadlinesICS(u, tasks, now))
}
