package csvfile

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Order says what comes first in a date such as 04/01/2027.
type Order string

const (
	// Unknown means that nothing in the column settles it.
	Unknown    Order = ""
	DayFirst   Order = "day_first"
	MonthFirst Order = "month_first"
)

var (
	// Some tools add a time, which does not matter for a day.
	timeOfDay = `(?:[T ]\s*\d{1,2}:\d{2}.*)?$`
	yearFirst = regexp.MustCompile(`^(\d{4})([-/.])(\d{1,2})([-/.])(\d{1,2})` + timeOfDay)
	yearLast  = regexp.MustCompile(`^(\d{1,2})([-/.])(\d{1,2})([-/.])(\d{4}|\d{2})` + timeOfDay)
)

// numbers returns the parts of a date from left to right.
func numbers(pattern *regexp.Regexp, value string) (parts [3]int, ok bool) {
	found := pattern.FindStringSubmatch(strings.TrimSpace(value))
	if found == nil || found[2] != found[4] {
		return parts, false
	}
	for n := range parts {
		parts[n], _ = strconv.Atoi(found[2*n+1]) // only digits, and few of them
	}
	return parts, true
}

// ParseDate reads a day: an ISO date, or numbers separated by a slash, dot or hyphen. order
// only matters when the year comes last. A year with two digits is in this century.
func ParseDate(value string, order Order) (time.Time, bool) {
	if p, ok := numbers(yearFirst, value); ok {
		return day(p[0], p[1], p[2])
	}
	p, ok := numbers(yearLast, value)
	if !ok {
		return time.Time{}, false
	}
	if p[2] < 100 {
		p[2] += 2000
	}
	switch {
	case order == DayFirst:
		return day(p[2], p[1], p[0])
	case order == MonthFirst:
		return day(p[2], p[0], p[1])
	case p[0] == p[1]:
		return day(p[2], p[0], p[0])
	}
	return time.Time{}, false
}

func day(year, month, d int) (time.Time, bool) {
	t := time.Date(year, time.Month(month), d, 0, 0, 0, 0, time.UTC)
	return t, year > 0 && t.Year() == year && int(t.Month()) == month && t.Day() == d
}

// FindOrder looks for a date that can only be read one way. ask is true when there are dates
// that could mean two days and nothing settles which, or when the dates contradict each other.
func FindOrder(values []string) (order Order, ask bool) {
	open, dayFirst, monthFirst := false, false, false
	for _, value := range values {
		p, ok := numbers(yearLast, value)
		if !ok {
			continue
		}
		switch _, asDay := ParseDate(value, DayFirst); {
		case p[0] == p[1]:
		case p[0] <= 12 && p[1] <= 12:
			open = true
		case asDay:
			dayFirst = true
		default:
			if _, asMonth := ParseDate(value, MonthFirst); asMonth {
				monthFirst = true
			}
		}
	}
	switch {
	case dayFirst && monthFirst:
		return Unknown, true
	case dayFirst:
		return DayFirst, false
	case monthFirst:
		return MonthFirst, false
	}
	return Unknown, open
}
