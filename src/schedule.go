package main

import (
	"strconv"
	"strings"
	"time"
)

// 本应用对「星期」的约定与界面一致：0=周一 … 6=周日。
// Go 的 time.Weekday 是 0=周日，转换一下。
func weekdayMon(t time.Time) int {
	return (int(t.Weekday()) + 6) % 7
}

func parseHM(s string) (int, int) {
	s = strings.TrimSpace(s)
	parts := strings.SplitN(s, ":", 2)
	if len(parts) == 2 {
		h, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		m, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err1 == nil && err2 == nil && h >= 0 && h <= 23 && m >= 0 && m <= 59 {
			return h, m
		}
	}
	return 9, 0
}

var dtLayouts = []string{
	"2006-01-02 15:04:05",
	"2006-01-02 15:04",
	"2006-01-02T15:04:05",
	"2006-01-02T15:04",
	"2006/01/02 15:04",
}

func parseDateTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range dtLayouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func atClock(day time.Time, h, m int, loc *time.Location) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, loc)
}

// intervalBase 是间隔任务的起点：用户指定的 start > 任务创建时间 > 当前分钟。
func intervalBase(t *Task, now time.Time) time.Time {
	if s, ok := parseDateTime(t.Schedule.Start); ok {
		return s
	}
	if c, ok := parseDateTime(t.Created); ok {
		return c
	}
	return now.Truncate(time.Minute)
}

func daysInMonth(y int, mo time.Month, loc *time.Location) int {
	return time.Date(y, mo+1, 0, 0, 0, 0, 0, loc).Day()
}

// domOf 把「几号」收敛到当月合法日期：31 号遇上 2 月就推到 2 月最后一天。
func domOf(y int, mo time.Month, dom int, loc *time.Location) int {
	if dom < 1 {
		return 1
	}
	if d := daysInMonth(y, mo, loc); dom > d {
		return d
	}
	return dom
}

// monthlyOccurrence 找每月任务的触发时刻：forward=true 取下一次，false 取最近一次。
func monthlyOccurrence(s Schedule, now time.Time, forward bool) (time.Time, bool) {
	h, m := parseHM(s.Time)
	loc := now.Location()
	limit := 3
	for i := 0; i <= limit; i++ {
		offset := i
		if !forward {
			offset = -i
		}
		first := time.Date(now.Year(), now.Month()+time.Month(offset), 1, 0, 0, 0, 0, loc)
		day := domOf(first.Year(), first.Month(), s.DOM, loc)
		dt := time.Date(first.Year(), first.Month(), day, h, m, 0, 0, loc)
		if forward && dt.After(now) {
			return dt, true
		}
		if !forward && !dt.After(now) {
			return dt, true
		}
	}
	return time.Time{}, false
}

func hasWeekday(days []int, d int) bool {
	for _, v := range days {
		if v == d {
			return true
		}
	}
	return false
}

// prevOccurrence 返回「最近一个应当触发的时刻」（<= now）。
// 没有可用时刻（例如每周任务一天都没选、一次性任务时间还没到）时返回 ok=false。
func prevOccurrence(t *Task, now time.Time) (time.Time, bool) {
	s := t.Schedule
	h, m := parseHM(s.Time)

	switch s.Type {
	case "once":
		dt, ok := parseDateTime(s.Datetime)
		if !ok || dt.After(now) {
			return time.Time{}, false
		}
		return dt, true

	case "interval":
		minutes := s.Minutes
		if minutes < 1 {
			minutes = 60
		}
		base := intervalBase(t, now)
		if base.After(now) {
			return time.Time{}, false
		}
		// 首次触发在起点之后一个间隔，避免刚建好任务就立刻推一次
		i := int(now.Sub(base).Minutes()) / minutes
		if i < 1 {
			return time.Time{}, false
		}
		return base.Add(time.Duration(i*minutes) * time.Minute), true

	case "monthly":
		return monthlyOccurrence(s, now, false)

	case "weekly":
		if len(s.Weekdays) == 0 {
			return time.Time{}, false
		}
		for off := 0; off <= 7; off++ {
			day := now.AddDate(0, 0, -off)
			if !hasWeekday(s.Weekdays, weekdayMon(day)) {
				continue
			}
			dt := atClock(day, h, m, now.Location())
			if !dt.After(now) {
				return dt, true
			}
		}
		return time.Time{}, false

	default: // daily
		dt := atClock(now, h, m, now.Location())
		if dt.After(now) {
			dt = dt.AddDate(0, 0, -1)
		}
		return dt, true
	}
}

// nextOccurrence 返回「下一次触发时刻」（严格大于 now），用于界面上显示。
func nextOccurrence(t *Task, now time.Time) (time.Time, bool) {
	s := t.Schedule
	h, m := parseHM(s.Time)

	switch s.Type {
	case "once":
		dt, ok := parseDateTime(s.Datetime)
		if !ok || !dt.After(now) {
			return time.Time{}, false
		}
		return dt, true

	case "interval":
		minutes := s.Minutes
		if minutes < 1 {
			minutes = 60
		}
		base := intervalBase(t, now)
		if base.After(now) {
			return base.Add(time.Duration(minutes) * time.Minute), true
		}
		i := int(now.Sub(base).Minutes())/minutes + 1
		return base.Add(time.Duration(i*minutes) * time.Minute), true

	case "monthly":
		return monthlyOccurrence(s, now, true)

	case "weekly":
		if len(s.Weekdays) == 0 {
			return time.Time{}, false
		}
		for off := 0; off <= 7; off++ {
			day := now.AddDate(0, 0, off)
			if !hasWeekday(s.Weekdays, weekdayMon(day)) {
				continue
			}
			dt := atClock(day, h, m, now.Location())
			if dt.After(now) {
				return dt, true
			}
		}
		return time.Time{}, false

	default: // daily
		dt := atClock(now, h, m, now.Location())
		if !dt.After(now) {
			dt = dt.AddDate(0, 0, 1)
		}
		return dt, true
	}
}
