// Package timeutil parses the durations and times people type, and formats times for the
// home screen.
package timeutil

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var dayPrefixPattern = regexp.MustCompile(`^(\d+)d`)

// DefaultWakeHour is the time of day used when only a date is typed.
const DefaultWakeHour = 9

var dateLayouts = []string{"2006-01-02", "01/02/06", "1/2/06", "01/02/2006", "1/2/2006"}

var weekdays = map[string]time.Weekday{
	"sun": time.Sunday, "sunday": time.Sunday,
	"mon": time.Monday, "monday": time.Monday,
	"tue": time.Tuesday, "tues": time.Tuesday, "tuesday": time.Tuesday,
	"wed": time.Wednesday, "wednesday": time.Wednesday,
	"thu": time.Thursday, "thur": time.Thursday, "thurs": time.Thursday,
	"thursday": time.Thursday,
	"fri":      time.Friday, "friday": time.Friday,
	"sat": time.Saturday, "saturday": time.Saturday,
}

// ParseDuration accepts Go durations plus whole days, e.g. "24h", "2d", "1d12h".
func ParseDuration(text string) (time.Duration, error) {
	text = strings.TrimSpace(text)
	match := dayPrefixPattern.FindStringSubmatch(text)
	if match == nil {
		return time.ParseDuration(text)
	}
	days, err := strconv.Atoi(match[1])
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q", text)
	}
	total := time.Duration(days) * 24 * time.Hour
	remainder := text[len(match[0]):]
	if remainder == "" {
		return total, nil
	}
	extra, err := time.ParseDuration(remainder)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q", text)
	}
	return total + extra, nil
}

// ParseTime reads a time typed by the user, in now's location. It accepts
// "2026-12-10 09:00", "12/10/26 09:00", either date alone (09:00), "09:00" (its next
// occurrence), "today" or "tomorrow" with an optional time, a weekday such as "thu 09:00"
// (its next occurrence), and an offset such as "+2h" or "+3d".
func ParseTime(text string, now time.Time) (time.Time, error) {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return time.Time{}, errors.New("empty time")
	}
	if strings.HasPrefix(text, "+") {
		offset, err := ParseDuration(text[1:])
		if err != nil {
			return time.Time{}, err
		}
		return now.Add(offset), nil
	}
	fields := strings.Fields(text)
	if len(fields) > 2 {
		return time.Time{}, fmt.Errorf("cannot read time %q", text)
	}
	if len(fields) == 1 {
		if hour, minute, ok := parseClock(fields[0]); ok {
			return nextOccurrenceOfClock(now, hour, minute), nil
		}
	}
	hour, minute := DefaultWakeHour, 0
	if len(fields) == 2 {
		var ok bool
		if hour, minute, ok = parseClock(fields[1]); !ok {
			return time.Time{}, fmt.Errorf("cannot read time of day %q", fields[1])
		}
	}
	return resolveDay(fields[0], now, hour, minute)
}

func resolveDay(day string, now time.Time, hour, minute int) (time.Time, error) {
	location := now.Location()
	startOfToday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location)
	atClock := func(date time.Time) time.Time {
		return time.Date(date.Year(), date.Month(), date.Day(), hour, minute, 0, 0, location)
	}
	switch day {
	case "today":
		return atClock(startOfToday), nil
	case "tomorrow":
		return atClock(startOfToday.AddDate(0, 0, 1)), nil
	}
	if weekday, ok := weekdays[day]; ok {
		daysAhead := (int(weekday) - int(now.Weekday()) + 7) % 7
		candidate := atClock(startOfToday.AddDate(0, 0, daysAhead))
		if !candidate.After(now) {
			candidate = candidate.AddDate(0, 0, 7)
		}
		return candidate, nil
	}
	for _, layout := range dateLayouts {
		if date, err := time.ParseInLocation(layout, day, location); err == nil {
			return atClock(date), nil
		}
	}
	return time.Time{}, fmt.Errorf("cannot read date %q", day)
}

func parseClock(text string) (hour, minute int, ok bool) {
	clock, err := time.Parse("15:04", text)
	if err != nil {
		return 0, 0, false
	}
	return clock.Hour(), clock.Minute(), true
}

func nextOccurrenceOfClock(now time.Time, hour, minute int) time.Time {
	candidate := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())
	if !candidate.After(now) {
		candidate = candidate.AddDate(0, 0, 1)
	}
	return candidate
}

// FormatAge renders a duration compactly: "<1m", "4m", "3h", "2d".
func FormatAge(duration time.Duration) string {
	switch {
	case duration < time.Minute:
		return "<1m"
	case duration < time.Hour:
		return fmt.Sprintf("%dm", int(duration/time.Minute))
	case duration < 24*time.Hour:
		return fmt.Sprintf("%dh", int(duration/time.Hour))
	default:
		return fmt.Sprintf("%dd", int(duration/(24*time.Hour)))
	}
}

// FormatCheckBack renders a check-back time as "09:42" when it is today, else as FormatWhen.
func FormatCheckBack(moment, now time.Time) string {
	moment = moment.In(now.Location())
	if moment.Year() == now.Year() && moment.YearDay() == now.YearDay() {
		return moment.Format("15:04")
	}
	return FormatWhen(moment, now)
}

// FormatWhen renders a moment as "Thu 09:00" when it is within six days of now, and as
// "12/10/26 09:00" otherwise.
func FormatWhen(moment, now time.Time) string {
	moment = moment.In(now.Location())
	distance := moment.Sub(now)
	if distance < 0 {
		distance = -distance
	}
	if distance < 6*24*time.Hour {
		return moment.Format("Mon 15:04")
	}
	return moment.Format("01/02/06 15:04")
}
