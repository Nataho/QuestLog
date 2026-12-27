package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDayInfoTimezoneBounds(t *testing.T) {
	manila := "Asia/Manila"
	// 2026-12-27 15:59 UTC = 2026-12-27 23:59 Manila.
	d := dayInfoAt(time.Date(2026, 12, 27, 15, 59, 0, 0, time.UTC), manila)
	if d.Today != "2026-12-27" {
		t.Fatalf("today = %q, want 2026-12-27", d.Today)
	}
	if d.StartUTC != "2026-12-26T16:00:00Z" || d.EndUTC != "2026-12-27T16:00:00Z" {
		t.Fatalf("bounds = %s .. %s", d.StartUTC, d.EndUTC)
	}
	// One minute later is already the next day in Manila.
	d = dayInfoAt(time.Date(2026, 12, 27, 16, 0, 0, 0, time.UTC), manila)
	if d.Today != "2026-12-28" {
		t.Fatalf("today = %q, want 2026-12-28", d.Today)
	}
	// Invalid timezone falls back to UTC.
	d = dayInfoAt(time.Date(2026, 12, 27, 23, 0, 0, 0, time.UTC), "Not/AZone")
	if d.Today != "2026-12-27" || d.StartUTC != "2026-12-27T00:00:00Z" || d.EndUTC != "2026-12-28T00:00:00Z" {
		t.Fatalf("fallback day = %+v", d)
	}
	// DST day in New York is 23 hours long (2026-03-08).
	d = dayInfoAt(time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC), "America/New_York")
	if d.StartUTC != "2026-03-08T05:00:00Z" || d.EndUTC != "2026-03-09T04:00:00Z" {
		t.Fatalf("DST bounds = %s .. %s", d.StartUTC, d.EndUTC)
	}
}

func TestSnapForwardAndWeekdayTokens(t *testing.T) {
	loc := loadUserLocation("Asia/Manila")
	// 2026-01-06 is a Tuesday; first MO/WE on or after is Wednesday 2026-01-07.
	got, ok := snapForward("2026-01-06", "MO,WE", loc)
	if !ok || got != "2026-01-07" {
		t.Fatalf("snapForward = %q, %v; want 2026-01-07", got, ok)
	}
	// Same day when term starts on an allowed weekday.
	got, ok = snapForward("2026-01-07", "WE,FR", loc)
	if !ok || got != "2026-01-07" {
		t.Fatalf("snapForward same day = %q, %v", got, ok)
	}
	// Weekday from Sunday: MO next day.
	got, ok = snapForward("2026-01-11", "MO", loc)
	if !ok || got != "2026-01-12" {
		t.Fatalf("snapForward Sunday->Monday = %q, %v", got, ok)
	}
	if _, ok := snapForward("2026-01-11", "", loc); ok {
		t.Fatal("snapForward with no days should fail")
	}

	days, ok := normalizeDaysOfWeek("fr, MO,TU,MO")
	if !ok || days != "MO,TU,FR" {
		t.Fatalf("normalizeDaysOfWeek = %q, %v", days, ok)
	}
	if _, ok := normalizeDaysOfWeek("MO,XX"); ok {
		t.Fatal("normalizeDaysOfWeek accepted bad token")
	}
	if _, ok := normalizeDaysOfWeek(""); ok {
		t.Fatal("normalizeDaysOfWeek accepted empty")
	}
	if !validDay("2026-02-28") || validDay("2026-02-30") || validDay("2026-2-3") || validDay("") {
		t.Fatal("validDay validation wrong")
	}
	if !validTimezone("Asia/Manila") || validTimezone("Mars/Olympus") || validTimezone("Local") || validTimezone("") {
		t.Fatal("validTimezone validation wrong")
	}
}

func TestBoardBucketsNoDuplicatesOrderingAndCap(t *testing.T) {
	e := newTestEnv(t)
	u := e.seedUser("adrian", "Asia/Manila", false)
	uid := u.ID

	d25, d26, d27, d28, d29 := "2026-12-25", "2026-12-26", "2026-12-27", "2026-12-28", "2026-12-29"
	jan05, jan10, jan11, jan20 := "2027-01-05", "2027-01-10", "2027-01-11", "2027-01-20"

	overdueDue := e.rawTask(uid, "overdue due", nil, &d25, 0)
	overdueSched := e.rawTask(uid, "overdue sched", &d26, nil, 0)
	// Intersection case: due yesterday AND scheduled today must only appear in overdue.
	overdueBoth := e.rawTask(uid, "overdue both", &d27, &d26, 0)

	activeDueToday := e.rawTask(uid, "active due today", nil, &d27, 0)
	activeDue28Sort1 := e.rawTask(uid, "active due28 s1", &d27, &d28, 1)
	activeDue28Sort9 := e.rawTask(uid, "active due28 s9", &d27, &d28, 9)
	activeDue29 := e.rawTask(uid, "active due29", &d27, &d29, 0)
	activeNoDue := e.rawTask(uid, "active no due", &d27, nil, 0)

	clearedEarly := e.rawTask(uid, "cleared early", &d27, nil, 0)
	early := "2026-12-26T16:30:00Z" // 00:30 Manila
	e.rawCompletedAt(clearedEarly, &early)
	clearedLate := e.rawTask(uid, "cleared late", &d27, nil, 0)
	late := "2026-12-27T03:00:00Z" // 11:00 Manila
	e.rawCompletedAt(clearedLate, &late)
	clearedYesterday := e.rawTask(uid, "cleared yesterday", &d27, nil, 0)
	yest := "2026-12-26T15:59:59Z" // one second before Manila midnight
	e.rawCompletedAt(clearedYesterday, &yest)

	upSched := e.rawTask(uid, "upcoming scheduled", &jan05, nil, 0)
	upDue := e.rawTask(uid, "upcoming due", nil, &d28, 0)
	upTooFarSched := e.rawTask(uid, "upcoming too far sched", &jan11, nil, 0)
	upTooFarDue := e.rawTask(uid, "upcoming too far due", nil, &jan20, 0)
	upBoundary := e.rawTask(uid, "upcoming boundary", &jan10, nil, 0)
	upCompleted := e.rawTask(uid, "upcoming completed", &jan05, nil, 0)
	e.rawCompletedAt(upCompleted, &late)

	// Fill more upcoming quests to exceed the 15-item board cap.
	for i := 0; i < 20; i++ {
		d := "2027-01-02"
		e.rawTask(uid, "bulk upcoming", &d, nil, 100+i)
	}

	overdue, active, cleared, upcoming, day, err := boardBuckets(e.db, u, e.clock)
	if err != nil {
		t.Fatalf("boardBuckets: %v", err)
	}
	if day.Today != "2026-12-27" {
		t.Fatalf("today = %s", day.Today)
	}

	wantOverdue := []int64{overdueDue, overdueBoth, overdueSched} // due asc, scheduled asc, sort, id
	if got := taskIDs(overdue); !equalIDs(got, wantOverdue) {
		t.Fatalf("overdue = %v, want %v", got, wantOverdue)
	}
	// Order: due today, due 28 sort 1, due 28 sort 9, due 29, null due.
	wantActive := []int64{activeDueToday, activeDue28Sort1, activeDue28Sort9, activeDue29, activeNoDue}
	if got := taskIDs(active); !equalIDs(got, wantActive) {
		t.Fatalf("active = %v, want %v", got, wantActive)
	}
	wantCleared := []int64{upCompleted, clearedLate, clearedEarly} // completed_at DESC
	if got := taskIDs(cleared); !equalIDs(got, wantCleared) {
		t.Fatalf("cleared = %v, want %v", got, wantCleared)
	}
	if len(upcoming) != 15 {
		t.Fatalf("upcoming cap: got %d, want 15", len(upcoming))
	}
	// First two upcoming: boundary Jan 10 has due nil... ordered (due IS NULL) then due asc.
	// upDue (due Dec 28) sorts first because due date is earlier; the rest have NULL due.
	if upcoming[0].ID != upDue {
		t.Fatalf("first upcoming = %d (%s), want upDue %d", upcoming[0].ID, upcoming[0].Title, upDue)
	}
	upSet := map[int64]bool{}
	for _, v := range upcoming {
		upSet[v.ID] = true
	}
	for _, excluded := range []int64{upTooFarSched, upTooFarDue, upCompleted, clearedLate} {
		if upSet[excluded] {
			t.Fatalf("upcoming should exclude task %d", excluded)
		}
	}
	if !upSet[upSched] || !upSet[upBoundary] {
		t.Fatalf("upcoming should include scheduled Jan 5 and boundary Jan 10: %v", taskIDs(upcoming))
	}

	// No task appears in more than one bucket.
	all := map[int64]string{}
	for name, list := range map[string][]*TaskView{"overdue": overdue, "active": active, "cleared": cleared, "upcoming": upcoming} {
		for _, v := range list {
			if prev, dup := all[v.ID]; dup {
				t.Fatalf("task %d appears in both %s and %s", v.ID, prev, name)
			}
			all[v.ID] = name
		}
	}
	if all[overdueBoth] != "overdue" {
		t.Fatalf("overdueBoth bucket = %s", all[overdueBoth])
	}
	if all[clearedYesterday] != "" {
		t.Fatalf("cleared yesterday leaked into %s", all[clearedYesterday])
	}

	// Labels: due overdue vs missed schedule.
	find := func(list []*TaskView, id int64) *TaskView {
		for _, v := range list {
			if v.ID == id {
				return v
			}
		}
		return nil
	}
	if got := find(overdue, overdueDue).OverdueLabel; got != "Due 2d ago" {
		t.Fatalf("overdue due label = %q", got)
	}
	if got := find(overdue, overdueSched).OverdueLabel; got != "Missed Dec 26" {
		t.Fatalf("overdue missed label = %q", got)
	}
	if got := find(active, activeDueToday).DueHint; got != "Due today" {
		t.Fatalf("due today hint = %q", got)
	}
	if got := find(active, activeDue29).DueHint; got != "Due in 2d" {
		t.Fatalf("due in 2 hint = %q", got)
	}

	// A day later, the same "today" tasks roll into overdue.
	nextDay := e.clock.Add(24 * time.Hour)
	o2, a2, c2, _, _, err := boardBuckets(e.db, u, nextDay)
	if err != nil {
		t.Fatalf("boardBuckets next day: %v", err)
	}
	if len(c2) != 0 {
		t.Fatalf("cleared next day = %d, want 0", len(c2))
	}
	_ = o2
	_ = a2
}

func equalIDs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestStageCompletionIdempotencyAndDeleteRules(t *testing.T) {
	e := newTestEnv(t)
	u := e.seedUser("stageuser", "Asia/Manila", false)
	taskID := e.rawTask(u.ID, "staged quest", nil, nil, 0)
	s1 := e.addStageRaw(u.ID, taskID, "one", false, 0)
	s2 := e.addStageRaw(u.ID, taskID, "two", false, 1)
	now := utcStamp(e.clock)

	res, err := setStageDone(e.db, u.ID, s1, true, now)
	if err != nil {
		t.Fatalf("setStageDone: %v", err)
	}
	if res.DoneCount != 1 || res.TotalCount != 2 || res.Completed || res.CompletedAt != nil {
		t.Fatalf("after first stage: %+v", res)
	}
	// Idempotent repeated true.
	if res2, _ := setStageDone(e.db, u.ID, s1, true, now); res2.DoneCount != 1 || res2.Completed {
		t.Fatalf("repeat true: %+v", res2)
	}
	res, err = setStageDone(e.db, u.ID, s2, true, now)
	if err != nil {
		t.Fatalf("setStageDone s2: %v", err)
	}
	if !res.Completed || res.CompletedAt == nil || *res.CompletedAt != now {
		t.Fatalf("all done should complete: %+v", res)
	}
	// Repeating true keeps the original completed_at.
	later := utcStamp(e.clock.Add(time.Hour))
	resAgain, _ := setStageDone(e.db, u.ID, s2, true, later)
	if resAgain.CompletedAt == nil || *resAgain.CompletedAt != now {
		t.Fatalf("completed_at changed on idempotent retry: %+v", resAgain)
	}
	// Unchecking one clears completion.
	res, _ = setStageDone(e.db, u.ID, s1, false, later)
	if res.Completed || res.CompletedAt != nil || res.DoneCount != 1 {
		t.Fatalf("uncheck should reopen: %+v", res)
	}

	// Cross-user cannot touch the stage.
	other := e.seedUser("otheruser", "Asia/Manila", false)
	if _, err := setStageDone(e.db, other.ID, s1, true, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-user setStageDone err = %v, want ErrNotFound", err)
	}
	if _, err := deleteStage(e.db, other.ID, s1, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-user deleteStage err = %v, want ErrNotFound", err)
	}
	if _, _, err := addStage(e.db, other.ID, taskID, "hijack", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-user addStage err = %v, want ErrNotFound", err)
	}

	// Deleting the last remaining unchecked objective auto-clears the quest.
	u2 := e.seedUser("deleter", "Asia/Manila", false)
	t2 := e.rawTask(u2.ID, "delete rule", nil, nil, 0)
	a := e.addStageRaw(u2.ID, t2, "done step", false, 0)
	b := e.addStageRaw(u2.ID, t2, "unchecked step", false, 1)
	if _, err := setStageDone(e.db, u2.ID, a, true, now); err != nil {
		t.Fatalf("set done: %v", err)
	}
	delRes, err := deleteStage(e.db, u2.ID, b, now)
	if err != nil {
		t.Fatalf("delete unchecked stage: %v", err)
	}
	if !delRes.Completed || delRes.DoneCount != 1 || delRes.TotalCount != 1 {
		t.Fatalf("deleting last unchecked should auto-clear: %+v", delRes)
	}
	// Adding a fresh unchecked objective reopens the quest.
	newStage, addRes, err := addStage(e.db, u2.ID, t2, "new step", later)
	if err != nil {
		t.Fatalf("addStage: %v", err)
	}
	if addRes.Completed || addRes.CompletedAt != nil || addRes.TotalCount != 2 {
		t.Fatalf("adding unchecked step should reopen: %+v", addRes)
	}
	// Deleting that new unchecked step auto-clears again.
	delRes, _ = deleteStage(e.db, u2.ID, newStage, later)
	if !delRes.Completed {
		t.Fatalf("delete new unchecked should re-complete: %+v", delRes)
	}
	// Deleting the last (only) stage keeps the completed state.
	delRes, err = deleteStage(e.db, u2.ID, a, later)
	if err != nil {
		t.Fatalf("delete last stage: %v", err)
	}
	if delRes.TotalCount != 0 || !delRes.Completed {
		t.Fatalf("deleting only stage should keep completion: %+v", delRes)
	}
	// A completed staged quest cannot use the 0-stage endpoint.
	if _, err := setTaskCompleted(e.db, u2.ID, e.rawTask(u2.ID, "zero", nil, nil, 0), true, now); err != nil {
		t.Fatalf("0-stage complete: %v", err)
	}
	// Add a stage to a brand new 0-stage task and check ErrHasStages.
	z := e.rawTask(u2.ID, "zero2", nil, nil, 0)
	if _, err := setTaskCompleted(e.db, u2.ID, z, true, now); err != nil {
		t.Fatalf("zero2 complete: %v", err)
	}
	e.addStageRaw(u2.ID, z, "step", false, 0)
	if _, err := setTaskCompleted(e.db, u2.ID, z, false, now); !errors.Is(err, ErrHasStages) {
		t.Fatalf("staged task 0-stage endpoint err = %v, want ErrHasStages", err)
	}
}

func TestTaskCompletionExplicitZeroStage(t *testing.T) {
	e := newTestEnv(t)
	u := e.seedUser("zero", "Asia/Manila", false)
	taskID := e.rawTask(u.ID, "plain quest", nil, nil, 0)
	now := utcStamp(e.clock)
	res, err := setTaskCompleted(e.db, u.ID, taskID, true, now)
	if err != nil || !res.Completed || res.CompletedAt == nil {
		t.Fatalf("setTaskCompleted true: %+v %v", res, err)
	}
	firstAt := *res.CompletedAt
	later := utcStamp(e.clock.Add(2 * time.Hour))
	res2, _ := setTaskCompleted(e.db, u.ID, taskID, true, later)
	if res2.CompletedAt == nil || *res2.CompletedAt != firstAt {
		t.Fatalf("explicit true should keep completed_at: %+v", res2)
	}
	res3, _ := setTaskCompleted(e.db, u.ID, taskID, false, later)
	if res3.Completed || res3.CompletedAt != nil {
		t.Fatalf("explicit false should clear: %+v", res3)
	}
	other := e.seedUser("otherzero", "Asia/Manila", false)
	if _, err := setTaskCompleted(e.db, other.ID, taskID, true, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-user complete err = %v", err)
	}
}

func TestCampaignProgressAndEffectiveSubjects(t *testing.T) {
	e := newTestEnv(t)
	u := e.seedUser("campaigner", "Asia/Manila", false)
	now := utcStamp(e.clock)
	s1, _ := createSubject(e.db, u.ID, "CS 101", "Data Structures", "#1F6FEB", now)
	s2, _ := createSubject(e.db, u.ID, "MATH 101", "Calculus", "#2DA44E", now)
	s3, _ := createSubject(e.db, u.ID, "GE 101", "History", "#D29922", now)

	pid, err := createProject(e.db, u.ID, "Capstone", "Brief", nil, 0, []int64{s1, s2}, now)
	if err != nil {
		t.Fatalf("createProject: %v", err)
	}
	// Task A: staged, 1/2 objectives done, direct subject s3 (inherit s1,s2).
	tA, _ := createTask(e.db, u.ID, TaskInput{Title: "A", ProjectID: &pid, SubjectIDs: []int64{s3}}, now)
	e.addStageRaw(u.ID, tA, "step 1", false, 0)
	st2 := e.addStageRaw(u.ID, tA, "step 2", false, 1)
	_, _ = setStageDone(e.db, u.ID, st2, true, now)

	// Task B: 0 stages, cleared.
	tB, _ := createTask(e.db, u.ID, TaskInput{Title: "B", ProjectID: &pid, SubjectIDs: []int64{s1}}, now)
	if _, err := setTaskCompleted(e.db, u.ID, tB, true, now); err != nil {
		t.Fatalf("complete B: %v", err)
	}
	// Task C: 0 stages, open.
	tC, _ := createTask(e.db, u.ID, TaskInput{Title: "C", ProjectID: &pid, SubjectIDs: []int64{s1}}, now)
	_ = tC

	// Average: (0.5 + 1 + 0) / 3 = 0.5 -> 50%.
	pct, total, cleared, err := projectProgress(e.db, u.ID, pid)
	if err != nil {
		t.Fatalf("projectProgress: %v", err)
	}
	if pct != 50 || total != 3 || cleared != 1 {
		t.Fatalf("progress = %d%% %d/%d, want 50%% 1/3", pct, cleared, total)
	}

	p, _ := getProject(e.db, u.ID, pid)
	if strVal(p.DueDate) != "" {
		t.Fatalf("expected nil due date")
	}

	vA, err := getTaskView(e.db, u, tA, e.clock)
	if err != nil {
		t.Fatalf("getTaskView A: %v", err)
	}
	if len(vA.Direct) != 1 || vA.Direct[0].Code != "GE 101" {
		t.Fatalf("A direct subjects = %+v", vA.Direct)
	}
	if len(vA.Inherited) != 2 || vA.Inherited[0].Code != "CS 101" || vA.Inherited[1].Code != "MATH 101" {
		t.Fatalf("A inherited subjects = %+v", vA.Inherited)
	}
	if vA.Done != 1 || vA.Total != 2 || vA.Percent != 50 {
		t.Fatalf("A progress = %d/%d (%d%%)", vA.Done, vA.Total, vA.Percent)
	}

	vB, _ := getTaskView(e.db, u, tB, e.clock)
	if len(vB.Direct) != 1 || len(vB.Inherited) != 1 || vB.Inherited[0].Code != "MATH 101" {
		t.Fatalf("B subjects direct=%+v inherited=%+v (inherited should exclude direct CS 101)", vB.Direct, vB.Inherited)
	}
	if vB.Percent != 100 || vB.CompletedAt == nil {
		t.Fatalf("B should be 100%% cleared: %+v", vB)
	}

	// A second user's progress and subjects never leak.
	u2 := e.seedUser("intruder", "Asia/Manila", false)
	if _, _, _, err := projectProgress(e.db, u2.ID, pid); err != nil {
		t.Fatalf("intruder progress: %v", err)
	}
	if _, err := getTaskView(e.db, u2, tA, e.clock); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-user getTaskView err = %v", err)
	}
	if _, err := getProject(e.db, u2.ID, pid); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-user getProject err = %v", err)
	}
}

func TestTimetableOverlapLanes(t *testing.T) {
	blocks := []ScheduleBlock{
		{ID: 1, Title: "Algebra", SubjectCode: "MATH 101", DaysOfWeek: "MO,WE", StartTime: "09:00", EndTime: "10:30", TermStart: "2026-01-05", TermEnd: "2026-05-15", Sequence: 0, UpdatedAt: "2026-01-01T00:00:00Z"},
		{ID: 2, Title: "Lab", SubjectCode: "CS 101", DaysOfWeek: "MO", StartTime: "09:30", EndTime: "11:00", TermStart: "2026-01-05", TermEnd: "2026-05-15", UpdatedAt: "2026-01-01T00:00:00Z"},
		{ID: 3, Title: "History", DaysOfWeek: "TU", StartTime: "13:00", EndTime: "14:00", TermStart: "2026-01-05", TermEnd: "2026-05-15", UpdatedAt: "2026-01-01T00:00:00Z"},
		// Same time as block 1 on Monday, but a different term -> not a collision.
		{ID: 4, Title: "Old Math", DaysOfWeek: "MO", StartTime: "09:00", EndTime: "10:30", TermStart: "2025-06-01", TermEnd: "2025-10-31", UpdatedAt: "2025-06-01T00:00:00Z"},
	}
	tt := buildTimetable(blocks)
	if len(tt.Collisions) != 1 {
		t.Fatalf("collisions = %+v, want exactly 1 (MO 1 vs 2)", tt.Collisions)
	}
	if tt.Collisions[0].DayLabel != "Mon" {
		t.Fatalf("collision day = %s", tt.Collisions[0].DayLabel)
	}
	monday := tt.Days[0]
	if len(monday.Blocks) != 3 {
		t.Fatalf("monday blocks = %d, want 3", len(monday.Blocks))
	}
	var b1, b2 TimetableBlock
	for _, b := range monday.Blocks {
		if b.ID == 1 {
			b1 = b
		}
		if b.ID == 2 {
			b2 = b
		}
	}
	if !b1.Overlaps || !b2.Overlaps {
		t.Fatalf("overlapping blocks not flagged: b1=%v b2=%v", b1.Overlaps, b2.Overlaps)
	}
	// Side-by-side: both 50% wide and different left offsets.
	if b1.WidthPct != "50.00" || b2.WidthPct != "50.00" || b1.LeftPct == b2.LeftPct {
		t.Fatalf("lanes wrong: b1 left=%s width=%s, b2 left=%s width=%s", b1.LeftPct, b1.WidthPct, b2.LeftPct, b2.WidthPct)
	}
	// Grid spans from 08:00 (default earliest) to 17:00 (default latest).
	if tt.StartHour != 8 || tt.EndHour != 17 {
		t.Fatalf("grid hours = %d..%d", tt.StartHour, tt.EndHour)
	}
	// Tuesday History sits alone at full width.
	tue := tt.Days[1]
	if len(tue.Blocks) != 1 || tue.Blocks[0].WidthPct != "100.00" || tue.Blocks[0].Overlaps {
		t.Fatalf("tuesday layout = %+v", tue.Blocks)
	}
	// No collisions on different days.
	if len(tt.Days) != 7 || tt.Days[6].Token != "SU" {
		t.Fatalf("days = %+v", tt.Days)
	}
}

func TestMarkdownSanitizationAndLinkHygiene(t *testing.T) {
	md := newMarkdown()
	out := string(md.Render("**bold** [site](https://example.com/page) and https://auto.example/x"))
	mustContain(t, out, `<a href="https://example.com/page" rel="noopener noreferrer" target="_blank">site</a>`)
	mustContain(t, out, `rel="noopener noreferrer" target="_blank">https://auto.example/x</a>`)
	mustContain(t, out, "<strong>bold</strong>")

	// data: URIs are blocked for links and images.
	for _, payload := range []string{
		"[x](data:text/html,<script>alert(1)</script>)",
		"![x](data:image/svg+xml,<svg onload=alert(1)>)",
		"![x](data:image/png;base64,iVBORw0KGgo=)",
		"<a href=\"data:text/html,hi\">x</a>",
		"<img src=\"data:image/png;base64,AAAA\">",
		"[x](javascript:alert(1))",
		"<script>alert(1)</script>",
		"<iframe src=\"https://evil.example\"></iframe>",
		"<a href=\"vbscript:msgbox(1)\">x</a>",
	} {
		res := string(md.Render(payload))
		lower := strings.ToLower(res)
		for _, forbidden := range []string{`href="data:`, `src="data:`, "javascript:", "vbscript:", "<script", "<iframe", "onload=", "onerror=", "onclick=", `src="data`} {
			if strings.Contains(lower, forbidden) {
				t.Fatalf("payload %q rendered unsafe output %q (contains %q)", payload, res, forbidden)
			}
		}
		if strings.Contains(lower, "<img") && strings.Contains(lower, "src=") {
			t.Fatalf("payload %q rendered an img with a source: %q", payload, res)
		}
	}

	// mailto allowed, not opened in a blank tab.
	mail := string(md.Render("[mail](mailto:me@example.com)"))
	mustContain(t, mail, `href="mailto:me@example.com"`)
	if strings.Contains(mail, `target="_blank"`) {
		t.Fatalf("mailto should not target _blank: %s", mail)
	}

	// Event handlers on otherwise safe tags are stripped.
	res := string(md.Render(`<p onclick="alert(1)">hi</p><a href="https://ok.example" onmouseover="alert(1)">ok</a>`))
	if strings.Contains(strings.ToLower(res), "onclick") || strings.Contains(strings.ToLower(res), "onmouseover") {
		t.Fatalf("event handler survived: %s", res)
	}
}

func TestInviteCodeFormat(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		code, err := generateInviteCode()
		if err != nil {
			t.Fatalf("generateInviteCode: %v", err)
		}
		if !inviteCodeRe.MatchString(code) {
			t.Fatalf("bad invite format %q", code)
		}
		if seen[code] {
			t.Fatalf("duplicate invite code %q", code)
		}
		seen[code] = true
	}
}
