package timeutil

import (
	"testing"
	"time"
)

var friday = time.Date(2026, 12, 4, 10, 30, 0, 0, time.FixedZone("IST", 5*3600+1800))

func TestParseDuration(t *testing.T) {
	cases := map[string]time.Duration{
		"24h":   24 * time.Hour,
		"2d":    48 * time.Hour,
		"1d12h": 36 * time.Hour,
		"90m":   90 * time.Minute,
	}
	for input, expected := range cases {
		actual, err := ParseDuration(input)
		if err != nil || actual != expected {
			t.Errorf("ParseDuration(%q) = %v, %v; want %v", input, actual, err, expected)
		}
	}
	if _, err := ParseDuration("soon"); err == nil {
		t.Error("ParseDuration(\"soon\") should fail")
	}
}

func TestParseTime(t *testing.T) {
	location := friday.Location()
	at := func(year int, month time.Month, day, hour, minute int) time.Time {
		return time.Date(year, month, day, hour, minute, 0, 0, location)
	}
	cases := map[string]time.Time{
		"2026-12-10 09:00": at(2026, 12, 10, 9, 0),
		"12/10/26 14:30":   at(2026, 12, 10, 14, 30),
		"2026-12-10":       at(2026, 12, 10, 9, 0),
		"11:00":            at(2026, 12, 4, 11, 0),
		"09:00":            at(2026, 12, 5, 9, 0),
		"tomorrow":         at(2026, 12, 5, 9, 0),
		"today 17:00":      at(2026, 12, 4, 17, 0),
		"thu 09:00":        at(2026, 12, 10, 9, 0),
		"Fri 09:00":        at(2026, 12, 11, 9, 0),
		"fri 12:00":        at(2026, 12, 4, 12, 0),
		"+2h":              friday.Add(2 * time.Hour),
		"+3d":              friday.Add(72 * time.Hour),
	}
	for input, expected := range cases {
		actual, err := ParseTime(input, friday)
		if err != nil || !actual.Equal(expected) {
			t.Errorf("ParseTime(%q) = %v, %v; want %v", input, actual, err, expected)
		}
	}
	for _, input := range []string{"", "next week", "2026-13-40", "thu 25:00"} {
		if _, err := ParseTime(input, friday); err == nil {
			t.Errorf("ParseTime(%q) should fail", input)
		}
	}
}

func TestFormatAgeAndWhen(t *testing.T) {
	if FormatAge(4*time.Minute) != "4m" || FormatAge(49*time.Hour) != "2d" {
		t.Errorf("FormatAge gave %q and %q", FormatAge(4*time.Minute), FormatAge(49*time.Hour))
	}
	nextThursday := time.Date(2026, 12, 10, 9, 0, 0, 0, friday.Location())
	if FormatWhen(nextThursday, friday) != "Thu 09:00" {
		t.Errorf("FormatWhen near = %q", FormatWhen(nextThursday, friday))
	}
	farAway := time.Date(2027, 1, 20, 9, 0, 0, 0, friday.Location())
	if FormatWhen(farAway, friday) != "01/20/27 09:00" {
		t.Errorf("FormatWhen far = %q", FormatWhen(farAway, friday))
	}
}
