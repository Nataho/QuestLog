package main

import (
	"sort"
	"strconv"
	"strings"
)

type TimetableBlock struct {
	ScheduleBlock
	TopPct    string
	HeightPct string
	LeftPct   string
	WidthPct  string
	Overlaps  bool
}

type TimetableDay struct {
	Token  string
	Short  string
	Long   string
	Blocks []TimetableBlock
	Agenda []TimetableBlock
}

type Collision struct {
	DayLabel string
	A        string
	B        string
}

type Timetable struct {
	Days       []TimetableDay
	Hours      []int
	StartHour  int
	EndHour    int
	Collisions []Collision
	HasBlocks  bool
}

func f2(v float64) string {
	return strconv.FormatFloat(v, 'f', 2, 64)
}

func blockHasDay(b ScheduleBlock, token string) bool {
	for _, d := range strings.Split(b.DaysOfWeek, ",") {
		if strings.TrimSpace(d) == token {
			return true
		}
	}
	return false
}

func blockTimeOverlap(a, b ScheduleBlock) bool {
	as, ae := hmMinutes(a.StartTime), hmMinutes(a.EndTime)
	bs, be := hmMinutes(b.StartTime), hmMinutes(b.EndTime)
	return as < be && bs < ae
}

func blockTermsOverlap(a, b ScheduleBlock) bool {
	return a.TermStart <= b.TermEnd && b.TermStart <= a.TermEnd
}

func blockCollides(a, b ScheduleBlock) bool {
	return blockTimeOverlap(a, b) && blockTermsOverlap(a, b)
}

func blockSummary(b ScheduleBlock) string {
	prefix := b.Title
	if b.SubjectCode != "" {
		prefix = "[" + b.SubjectCode + "] " + b.Title
	}
	return b.StartTime + "-" + b.EndTime + " " + prefix
}

// buildTimetable lays out recurring blocks on a Monday-first weekly grid,
// placing overlapping blocks side-by-side in lanes and listing collisions.
func buildTimetable(blocks []ScheduleBlock) Timetable {
	tt := Timetable{HasBlocks: len(blocks) > 0}
	startMin := 8 * 60
	endMin := 17 * 60
	for _, b := range blocks {
		s, e := hmMinutes(b.StartTime), hmMinutes(b.EndTime)
		if s < startMin {
			startMin = s
		}
		if e > endMin {
			endMin = e
		}
	}
	startHour := startMin / 60
	endHour := (endMin + 59) / 60
	if endHour <= startHour {
		endHour = startHour + 1
	}
	if endHour > 24 {
		endHour = 24
	}
	tt.StartHour, tt.EndHour = startHour, endHour
	for h := startHour; h < endHour; h++ {
		tt.Hours = append(tt.Hours, h)
	}
	span := float64((endHour - startHour) * 60)
	base := float64(startHour * 60)

	seenCollision := map[string]bool{}
	for _, token := range weekdayTokens {
		day := TimetableDay{Token: token, Short: weekdayLabels[token], Long: weekdayLong[token]}
		var idx []int
		for i, b := range blocks {
			if blockHasDay(b, token) {
				idx = append(idx, i)
			}
		}
		// Sort day blocks by start, end, id.
		sort.SliceStable(idx, func(i, j int) bool {
			a, b := blocks[idx[i]], blocks[idx[j]]
			if a.StartTime != b.StartTime {
				return a.StartTime < b.StartTime
			}
			if a.EndTime != b.EndTime {
				return a.EndTime < b.EndTime
			}
			return a.ID < b.ID
		})

		// Record pairwise collisions for the warning banner.
		for i := 0; i < len(idx); i++ {
			for j := i + 1; j < len(idx); j++ {
				a, b := blocks[idx[i]], blocks[idx[j]]
				if blockCollides(a, b) {
					if a.ID > b.ID {
						a, b = b, a
					}
					key := token + ":" + strconv.FormatInt(a.ID, 10) + ":" + strconv.FormatInt(b.ID, 10)
					if !seenCollision[key] {
						seenCollision[key] = true
						tt.Collisions = append(tt.Collisions, Collision{
							DayLabel: weekdayLabels[token],
							A:        blockSummary(a),
							B:        blockSummary(b),
						})
					}
				}
			}
		}

		// Find collision-connected groups so unrelated terms sharing a time
		// slot do not squeeze each other's lanes.
		n := len(idx)
		parent := make([]int, n)
		for i := range parent {
			parent[i] = i
		}
		var find func(int) int
		find = func(x int) int {
			for parent[x] != x {
				parent[x] = parent[parent[x]]
				x = parent[x]
			}
			return x
		}
		union := func(a, b int) {
			ra, rb := find(a), find(b)
			if ra != rb {
				parent[rb] = ra
			}
		}
		for i := 0; i < n; i++ {
			for j := i + 1; j < n; j++ {
				if blockCollides(blocks[idx[i]], blocks[idx[j]]) {
					union(i, j)
				}
			}
		}
		groups := map[int][]int{}
		for i := 0; i < n; i++ {
			r := find(i)
			groups[r] = append(groups[r], i)
		}

		outs := make([]TimetableBlock, n)
		for _, positions := range groups {
			sort.SliceStable(positions, func(a, b int) bool {
				ba, bb := blocks[idx[positions[a]]], blocks[idx[positions[b]]]
				if ba.StartTime != bb.StartTime {
					return ba.StartTime < bb.StartTime
				}
				if ba.EndTime != bb.EndTime {
					return ba.EndTime < bb.EndTime
				}
				return ba.ID < bb.ID
			})
			// Interval partitioning inside the collision group; blocks that never
			// collide (even if they chain-overlap) may share a lane.
			var laneEnd []int
			laneOf := make([]int, len(positions))
			for k, p := range positions {
				b := blocks[idx[p]]
				s, e := hmMinutes(b.StartTime), hmMinutes(b.EndTime)
				lane := -1
				for l := range laneEnd {
					if laneEnd[l] <= s {
						lane = l
						break
					}
				}
				if lane == -1 {
					lane = len(laneEnd)
					laneEnd = append(laneEnd, e)
				} else {
					laneEnd[lane] = e
				}
				laneOf[k] = lane
			}
			lanes := len(laneEnd)
			for k, p := range positions {
				bi := idx[p]
				b := blocks[bi]
				top := (float64(hmMinutes(b.StartTime)) - base) / span * 100
				height := float64(hmMinutes(b.EndTime)-hmMinutes(b.StartTime)) / span * 100
				overlaps := false
				for _, other := range positions {
					if other != p && blockCollides(b, blocks[idx[other]]) {
						overlaps = true
						break
					}
				}
				outs[p] = TimetableBlock{
					ScheduleBlock: b,
					TopPct:        f2(top),
					HeightPct:     f2(height),
					LeftPct:       f2(float64(laneOf[k]) * 100 / float64(lanes)),
					WidthPct:      f2(100 / float64(lanes)),
					Overlaps:      overlaps,
				}
			}
		}
		day.Blocks = outs
		day.Agenda = append([]TimetableBlock(nil), outs...)
		tt.Days = append(tt.Days, day)
	}
	return tt
}
