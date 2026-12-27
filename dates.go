package main

import (
	"strings"
	"time"
	_ "time/tzdata"
)

const (
	dateLayout  = "2006-01-02"
	stampLayout = "2006-01-02T15:04:05Z"
)

var weekdayTokens = []string{"MO", "TU", "WE", "TH", "FR", "SA", "SU"}

var weekdayLabels = map[string]string{
	"MO": "Mon", "TU": "Tue", "WE": "Wed", "TH": "Thu", "FR": "Fri", "SA": "Sat", "SU": "Sun",
}

var weekdayLong = map[string]string{
	"MO": "Monday", "TU": "Tuesday", "WE": "Wednesday", "TH": "Thursday", "FR": "Friday", "SA": "Saturday", "SU": "Sunday",
}

// validDay reports whether s is a real calendar date in YYYY-MM-DD form.
func validDay(s string) bool {
	if len(s) != 10 {
		return false
	}
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		return false
	}
	return t.Format(dateLayout) == s
}

func parseDay(s string) time.Time {
	t, _ := time.Parse(dateLayout, s)
	return t
}

func addDays(day string, n int) string {
	return parseDay(day).AddDate(0, 0, n).Format(dateLayout)
}

// daysBetween returns a - b in whole calendar days.
func daysBetween(a, b string) int {
	return int(parseDay(a).Sub(parseDay(b)).Hours() / 24)
}

// loadUserLocation resolves an IANA timezone, falling back to UTC when invalid.
func loadUserLocation(tz string) *time.Location {
	tz = strings.TrimSpace(tz)
	if tz == "" || tz == "Local" {
		return time.UTC
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC
	}
	return loc
}

// validTimezone reports whether tz is an IANA zone name we accept from users.
func validTimezone(tz string) bool {
	tz = strings.TrimSpace(tz)
	if tz == "" || tz == "Local" {
		return false
	}
	_, err := time.LoadLocation(tz)
	return err == nil
}

// DayInfo describes the user's local "today" and its UTC bounds.
type DayInfo struct {
	Today    string
	Loc      *time.Location
	StartUTC string
	EndUTC   string
}

func dayInfoAt(now time.Time, tz string) DayInfo {
	loc := loadUserLocation(tz)
	local := now.In(loc)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	end := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, loc)
	return DayInfo{
		Today:    start.Format(dateLayout),
		Loc:      loc,
		StartUTC: utcStamp(start),
		EndUTC:   utcStamp(end),
	}
}

func weekdayToken(t time.Weekday) string {
	// Go: Sunday=0 ... Saturday=6; tokens start at Monday.
	idx := (int(t) + 6) % 7
	return weekdayTokens[idx]
}

// normalizeDaysOfWeek validates comma-separated RFC 5545 day tokens and returns
// them in Monday-first canonical order.
func normalizeDaysOfWeek(raw string) (string, bool) {
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		tok := strings.ToUpper(strings.TrimSpace(part))
		if tok == "" {
			continue
		}
		valid := false
		for _, w := range weekdayTokens {
			if tok == w {
				valid = true
				break
			}
		}
		if !valid {
			return "", false
		}
		seen[tok] = true
	}
	var out []string
	for _, w := range weekdayTokens {
		if seen[w] {
			out = append(out, w)
		}
	}
	if len(out) == 0 {
		return "", false
	}
	return strings.Join(out, ","), true
}

func validTimeHM(s string) bool {
	if len(s) != 5 {
		return false
	}
	t, err := time.Parse("15:04", s)
	return err == nil && t.Format("15:04") == s
}

// hmMinutes converts HH:MM to minutes since midnight.
func hmMinutes(s string) int {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0
	}
	return t.Hour()*60 + t.Minute()
}

func minutesHM(m int) string {
	return time.Date(2000, 1, 1, m/60, m%60, 0, 0, time.UTC).Format("15:04")
}

// friendlyDay renders "Jan 2" for a YYYY-MM-DD date.
func friendlyDay(day string) string {
	if !validDay(day) {
		return day
	}
	return parseDay(day).Format("Jan 2")
}

func friendlyDayYear(day string) string {
	if !validDay(day) {
		return day
	}
	t := parseDay(day)
	if t.Year() == time.Now().Year() {
		return t.Format("Jan 2")
	}
	return t.Format("Jan 2, 2006")
}

// dueLabel builds the short human due hint used on quest cards.
func dueLabel(due string, today string) string {
	if due == "" {
		return "No due date"
	}
	d := daysBetween(due, today)
	switch {
	case d < 0:
		return "Due " + itoa(-d) + "d ago"
	case d == 0:
		return "Due today"
	case d == 1:
		return "Due tomorrow"
	default:
		return "Due in " + itoa(d) + "d"
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
