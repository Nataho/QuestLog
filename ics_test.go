package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func assertCRLF(t *testing.T, body string) {
	t.Helper()
	if body == "" {
		t.Fatal("empty ICS body")
	}
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '\n':
			if i == 0 || body[i-1] != '\r' {
				t.Fatalf("bare LF at byte %d in ICS", i)
			}
		case '\r':
			if i+1 >= len(body) || body[i+1] != '\n' {
				t.Fatalf("bare CR at byte %d in ICS", i)
			}
		}
	}
	if !strings.HasSuffix(body, "\r\n") {
		t.Fatal("ICS does not end with CRLF")
	}
}

func icsLines(body string) []string {
	body = strings.ReplaceAll(body, "\r\n ", "") // unfold continuation lines
	body = strings.ReplaceAll(body, "\r\n\t", "")
	return strings.Split(strings.TrimSuffix(body, "\r\n"), "\r\n")
}

func hasICSSLine(body, want string) bool {
	for _, line := range icsLines(body) {
		if line == want {
			return true
		}
	}
	return false
}

func dumpICS(t *testing.T, body string) string {
	t.Helper()
	return strings.ReplaceAll(body, "\r\n", "\n")
}

func TestScheduleICSContract(t *testing.T) {
	e := newTestEnv(t)
	e.clock = time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	client := e.registerAndLogin("planner", "Asia/Manila")
	u := e.userByName("planner")
	now := utcStamp(e.clock)
	sid, err := createSubject(e.db, u.ID, "CS 101", "Data Structures", "#1F6FEB", now)
	if err != nil {
		t.Fatalf("createSubject: %v", err)
	}
	blockID, err := createBlock(e.db, u.ID, BlockInput{
		SubjectID:  &sid,
		Title:      "Data Structures",
		DaysOfWeek: "MO,WE",
		StartTime:  "09:00",
		EndTime:    "10:30",
		Location:   "Room 204",
		Notes:      "Bring notes",
		TermStart:  "2026-01-06", // Tuesday -> snaps forward to Wednesday Jan 7
		TermEnd:    "2026-05-15",
	}, now)
	if err != nil {
		t.Fatalf("createBlock: %v", err)
	}
	// Block without a subject.
	plainID, err := createBlock(e.db, u.ID, BlockInput{
		Title:      "Assembly",
		DaysOfWeek: "FR",
		StartTime:  "07:30",
		EndTime:    "08:00",
		TermStart:  "2026-01-05",
		TermEnd:    "2026-01-30",
	}, now)
	if err != nil {
		t.Fatalf("createBlock plain: %v", err)
	}
	// Term never hits its weekday (Tuesday only, days=MO) -> must be skipped.
	neverID, _ := createBlock(e.db, u.ID, BlockInput{
		Title:      "Ghost Class",
		DaysOfWeek: "MO",
		StartTime:  "08:00",
		EndTime:    "09:00",
		TermStart:  "2026-01-06",
		TermEnd:    "2026-01-06",
	}, now)

	resp, body := e.get(client, "/export/schedule.ics")
	mustStatus(t, resp, http.StatusOK, body)
	if ct := resp.Header.Get("Content-Type"); ct != "text/calendar; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, `filename="questlog-schedule.ics"`) {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	assertCRLF(t, body)

	checks := []string{
		"X-WR-CALNAME:QuestLog Classes",
		"NAME:QuestLog Classes",
		"X-WR-TIMEZONE:Asia/Manila",
		fmt.Sprintf("UID:block-%d-u%d@questlog", blockID, u.ID),
		"DTSTART;TZID=Asia/Manila:20260107T090000",
		"DTEND;TZID=Asia/Manila:20260107T103000",
		"RRULE:FREQ=WEEKLY;BYDAY=MO,WE;UNTIL=20260515T155959Z",
		"SUMMARY:[CS 101] Data Structures",
		"SEQUENCE:0",
		"DTSTAMP:20260105T000000Z",
		"LOCATION:Room 204",
		"DESCRIPTION:Bring notes",
		fmt.Sprintf("UID:block-%d-u%d@questlog", plainID, u.ID),
		"SUMMARY:Assembly",
		"DTSTART;TZID=Asia/Manila:20260109T073000",
		"RRULE:FREQ=WEEKLY;BYDAY=FR;UNTIL=20260130T155959Z",
	}
	for _, want := range checks {
		if !hasICSSLine(body, want) {
			t.Fatalf("missing ICS line %q\n--- ICS ---\n%s", want, dumpICS(t, body))
		}
	}
	if strings.Contains(body, fmt.Sprintf("block-%d-u", neverID)) {
		t.Fatalf("ghost block should be skipped:\n%s", dumpICS(t, body))
	}
	for _, forbidden := range []string{"BEGIN:VALARM", "COLOR:", "CATEGORIES:"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("ICS must not contain %q:\n%s", forbidden, dumpICS(t, body))
		}
	}

	// Editing increments SEQUENCE and refreshes DTSTAMP.
	e.clock = time.Date(2026, 1, 6, 2, 0, 0, 0, time.UTC)
	if err := updateBlock(e.db, u.ID, BlockInput{
		ID:         blockID,
		SubjectID:  &sid,
		Title:      "Data Structures",
		DaysOfWeek: "MO,WE",
		StartTime:  "09:00",
		EndTime:    "10:45",
		Location:   "Room 204",
		Notes:      "Bring notes",
		TermStart:  "2026-01-06",
		TermEnd:    "2026-05-15",
	}, utcStamp(e.clock)); err != nil {
		t.Fatalf("updateBlock: %v", err)
	}
	resp, body = e.get(client, "/export/schedule.ics")
	mustStatus(t, resp, http.StatusOK, body)
	for _, want := range []string{"SEQUENCE:1", "DTSTAMP:20260106T020000Z", "DTEND;TZID=Asia/Manila:20260107T104500"} {
		if !hasICSSLine(body, want) {
			t.Fatalf("after update missing %q\n%s", want, dumpICS(t, body))
		}
	}

	// Another user's export never includes this user's blocks.
	otherClient := e.registerAndLogin("otherplanner", "UTC")
	_, otherBody := e.get(otherClient, "/export/schedule.ics")
	if strings.Contains(otherBody, fmt.Sprintf("block-%d-u%d@questlog", blockID, u.ID)) {
		t.Fatalf("other user's export leaked block:\n%s", dumpICS(t, otherBody))
	}
}

func TestScheduleICSTimezoneUTCAndSpecialCharacters(t *testing.T) {
	e := newTestEnv(t)
	e.clock = time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	u := e.seedUser("utcuser", "UTC", false)
	sid, _ := createSubject(e.db, u.ID, "ART 1", "Art", "#2DA44E", utcStamp(e.clock))
	b1, _ := createBlock(e.db, u.ID, BlockInput{
		SubjectID:  &sid,
		Title:      "Paint, draw; critique\\lab",
		DaysOfWeek: "MO",
		StartTime:  "13:00",
		EndTime:    "14:00",
		Location:   "Studio, Room 2; North",
		TermStart:  "2026-01-05",
		TermEnd:    "2026-01-26",
	}, utcStamp(e.clock))
	body := buildScheduleICS(u, mustBlocks(t, e, u.ID), e.clock)
	assertCRLF(t, body)
	// UTC timezone keeps an explicit TZID parameter per the QuestLog contract.
	if !hasICSSLine(body, "DTSTART;TZID=UTC:20260105T130000") {
		t.Fatalf("UTC TZID missing:\n%s", dumpICS(t, body))
	}
	if !hasICSSLine(body, "RRULE:FREQ=WEEKLY;BYDAY=MO;UNTIL=20260126T235959Z") {
		t.Fatalf("UTC UNTIL wrong:\n%s", dumpICS(t, body))
	}
	if !strings.Contains(body, fmt.Sprintf("UID:block-%d-u%d@questlog", b1, u.ID)) {
		t.Fatalf("block UID missing")
	}
	// Commas and semicolons in TEXT values must be escaped per RFC 5545.
	if !strings.Contains(body, `SUMMARY:[ART 1] Paint\, draw\; critique\\lab`) {
		t.Fatalf("summary not escaped correctly:\n%s", dumpICS(t, body))
	}
	if !strings.Contains(body, `LOCATION:Studio\, Room 2\; North`) {
		t.Fatalf("location not escaped correctly:\n%s", dumpICS(t, body))
	}
}

func mustBlocks(t *testing.T, e *testEnv, userID int64) []ScheduleBlock {
	t.Helper()
	b, err := listScheduleBlocks(e.db, userID)
	if err != nil {
		t.Fatalf("listScheduleBlocks: %v", err)
	}
	return b
}

func TestDeadlinesICSContract(t *testing.T) {
	e := newTestEnv(t)
	e.clock = time.Date(2026, 12, 27, 4, 0, 0, 0, time.UTC)
	client := e.registerAndLogin("deadliner", "Asia/Manila")
	u := e.userByName("deadliner")
	now := utcStamp(e.clock)

	sCS, _ := createSubject(e.db, u.ID, "CS 101", "Data Structures", "#1F6FEB", now)
	sMath, _ := createSubject(e.db, u.ID, "MATH 101", "Calculus", "#2DA44E", now)
	pid, _ := createProject(e.db, u.ID, "Capstone", "", nil, 0, []int64{sCS}, now)

	due := "2026-12-30"
	taskID, err := createTask(e.db, u.ID, TaskInput{
		Title:         "Thesis chapter 2",
		DescriptionMD: "Write it",
		ProjectID:     &pid,
		DueDate:       &due,
		SubjectIDs:    []int64{sMath},
	}, now)
	if err != nil {
		t.Fatalf("createTask: %v", err)
	}
	s1, _, _ := addStage(e.db, u.ID, taskID, "Outline", now)
	e.addStageRaw(u.ID, taskID, "Draft", false, 1)
	if _, err := setStageDone(e.db, u.ID, s1, true, now); err != nil {
		t.Fatalf("setStageDone: %v", err)
	}

	// 0-stage incomplete quest with no subjects/campaign.
	due2 := "2027-01-02"
	plainID, _ := createTask(e.db, u.ID, TaskInput{Title: "Buy lab coat", DueDate: &due2}, now)
	// Completed quest must be excluded.
	doneDue := "2026-12-29"
	doneID, _ := createTask(e.db, u.ID, TaskInput{Title: "Already finished", DueDate: &doneDue}, now)
	if _, err := setTaskCompleted(e.db, u.ID, doneID, true, now); err != nil {
		t.Fatalf("complete: %v", err)
	}
	// No due date -> excluded.
	_, _ = createTask(e.db, u.ID, TaskInput{Title: "Someday"}, now)

	resp, body := e.get(client, "/export/deadlines.ics")
	mustStatus(t, resp, http.StatusOK, body)
	if ct := resp.Header.Get("Content-Type"); ct != "text/calendar; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, `filename="questlog-deadlines.ics"`) {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	assertCRLF(t, body)

	checks := []string{
		"X-WR-CALNAME:QuestLog Deadlines",
		"NAME:QuestLog Deadlines",
		fmt.Sprintf("UID:task-%d-u%d@questlog", taskID, u.ID),
		// Direct subject MATH 101 first, inherited CS 101 also present.
		"SUMMARY:[MATH 101] Thesis chapter 2",
		"DTSTART;VALUE=DATE:20261230",
		"DTEND;VALUE=DATE:20261231",
		`DESCRIPTION:Guilds: MATH 101\, CS 101\nCampaign: Capstone\nProgress: 1/2 objectives`,
		fmt.Sprintf("UID:task-%d-u%d@questlog", plainID, u.ID),
		"SUMMARY:Buy lab coat",
		"DTSTART;VALUE=DATE:20270102",
		"DTEND;VALUE=DATE:20270103",
		"DESCRIPTION:Progress: 0/0 objectives",
	}
	for _, want := range checks {
		if !hasICSSLine(body, want) {
			t.Fatalf("missing ICS line %q\n--- ICS ---\n%s", want, dumpICS(t, body))
		}
	}
	if strings.Contains(body, fmt.Sprintf("task-%d-u", doneID)) || strings.Contains(body, "Already finished") {
		t.Fatalf("completed quest leaked into deadlines:\n%s", dumpICS(t, body))
	}
	if strings.Contains(body, "Someday") {
		t.Fatalf("task without due date leaked:\n%s", dumpICS(t, body))
	}
	for _, forbidden := range []string{"BEGIN:VALARM", "COLOR:", "CATEGORIES:", "X-WR-CALNAME:QuestLog Classes"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("deadlines ICS must not contain %q", forbidden)
		}
	}

	// Cross-user export excludes these events.
	otherClient := e.registerAndLogin("otherdeadliner", "Asia/Manila")
	_, otherBody := e.get(otherClient, "/export/deadlines.ics")
	if strings.Contains(otherBody, "Thesis chapter 2") || strings.Contains(otherBody, fmt.Sprintf("task-%d-u%d@questlog", taskID, u.ID)) {
		t.Fatalf("other user's deadline export leaked data:\n%s", dumpICS(t, otherBody))
	}
}

func TestSnapForwardICSExportDateBoundaries(t *testing.T) {
	// Term starts on a Sunday; Monday/Wednesday block snaps to Monday and UNTIL
	// converts 23:59:59 in Manila to 15:59:59Z.
	loc := loadUserLocation("Asia/Manila")
	day, ok := snapForward("2026-01-11", "MO,WE", loc)
	if !ok || day != "2026-01-12" {
		t.Fatalf("snap = %s %v", day, ok)
	}
	body := buildScheduleICS(&User{ID: 3, Timezone: "Asia/Manila"}, []ScheduleBlock{{
		ID: 9, Title: "Physics", SubjectCode: "PHYS 1", DaysOfWeek: "MO,WE",
		StartTime: "10:00", EndTime: "11:00", TermStart: "2026-01-11", TermEnd: "2026-01-12",
		UpdatedAt: "2026-01-01T00:00:00Z",
	}}, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	for _, want := range []string{
		"DTSTART;TZID=Asia/Manila:20260112T100000",
		"RRULE:FREQ=WEEKLY;BYDAY=MO,WE;UNTIL=20260112T155959Z",
		"UID:block-9-u3@questlog",
		"SUMMARY:[PHYS 1] Physics",
	} {
		if !hasICSSLine(body, want) {
			t.Fatalf("missing %q:\n%s", want, dumpICS(t, body))
		}
	}
}
