package util

import (
	"fmt"
	"time"
)

// NowIso returns the current UTC time as an ISO-8601 string with milliseconds, the format
// used across tok's data files.
func NowIso() string { return IsoAt(time.Now()) }

// IsoAt formats a time the way tok stores timestamps. All stored timestamps share this
// layout, so they order correctly as plain strings.
func IsoAt(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z07:00")
}

// ParseTime reads a timestamp as tok, Claude Code, and ccusage write it.
func ParseTime(ts string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, ts)
	return t, err == nil
}

// ParseDay returns the start of a day given as 2026-12-25, in local time.
func ParseDay(day string) (time.Time, bool) {
	t, err := time.ParseInLocation("2006-01-02", day, time.Local)
	return t, err == nil
}

// FirstDay returns the start of the first of the given number of days, the last of which is
// today, in local time.
func FirstDay(days int) time.Time {
	now := time.Now()
	return time.Date(now.Year(), now.Month(), now.Day()-days+1, 0, 0, 0, 0, time.Local)
}

// WithinDays reports whether ts is from today or one of the days before it, so 1 stands for
// today alone.
func WithinDays(ts string, days int) bool {
	t, ok := ParseTime(ts)
	return ok && !t.Before(FirstDay(days))
}

// LocalDay, LocalMonth, and LocalTime show a timestamp in the user's time zone.
func LocalDay(ts string) string   { return local(ts, "2006-01-02") }
func LocalMonth(ts string) string { return local(ts, "2006-01") }
func LocalTime(ts string) string  { return local(ts, "2006-01-02 15:04:05") }

func local(ts, layout string) string {
	if t, ok := ParseTime(ts); ok {
		return t.Local().Format(layout)
	}
	return ts
}

// LocalWeek returns the ISO 8601 week of a timestamp, such as 2026-W07.
func LocalWeek(ts string) string {
	t, ok := ParseTime(ts)
	if !ok {
		return ts
	}
	y, w := t.Local().ISOWeek()
	return fmt.Sprintf("%d-W%02d", y, w)
}

// RelativeTime renders how long ago ts was, in the largest sensible unit ("3d ago").
func RelativeTime(ts string) string {
	t, ok := ParseTime(ts)
	if !ok {
		return ts
	}
	sec := max(0, int(time.Since(t).Seconds()))
	if sec < 60 {
		return fmt.Sprintf("%ds ago", sec)
	}
	min := sec / 60
	if min < 60 {
		return fmt.Sprintf("%dm ago", min)
	}
	hr := min / 60
	if hr < 24 {
		return fmt.Sprintf("%dh ago", hr)
	}
	day := hr / 24
	if day < 30 {
		return fmt.Sprintf("%dd ago", day)
	}
	mo := day / 30
	if mo < 12 {
		return fmt.Sprintf("%dmo ago", mo)
	}
	return fmt.Sprintf("%dy ago", max(1, day/365))
}
