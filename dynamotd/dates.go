package dynamotd

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// dateLayouts are the layouts of a date format, in the format of Go's time package.
type dateLayouts struct {
	date, minutes, seconds string
}

// DefaultDateFormat is the name of the date format used if it's not configured.
const DefaultDateFormat = "iso"

var dateFormats = map[string]dateLayouts{
	// like ISO 8601, but easier to read
	DefaultDateFormat: {date: "2006-01-02", minutes: "2006-01-02 15:04", seconds: "2006-01-02 15:04:05 MST"},
	// the "medium" format of this locale in Unicode CLDR - with the month's name,
	// as f.e. 05/06/2026 is a different day outside of the US
	"en_US": {date: "Jan 2, 2006", minutes: "Jan 2, 2006, 3:04 PM", seconds: "Jan 2, 2006, 3:04:05 PM MST"},
}

var dateFormat = dateFormats[DefaultDateFormat]

// CheckDateFormat returns an error if there is no date format with this name.
func CheckDateFormat(name string) error {
	if _, ok := dateFormats[name]; !ok {
		return fmt.Errorf("unknown date format '%s' - available ones are: %s", name, strings.Join(slices.Sorted(maps.Keys(dateFormats)), ", "))
	}
	return nil
}

// SetDateFormat sets the format of all the dates shown.
func SetDateFormat(name string) error {
	if err := CheckDateFormat(name); err != nil {
		return err
	}
	dateFormat = dateFormats[name]
	return nil
}

// FormatDate formats a date without the time.
func FormatDate(t time.Time) string {
	return t.Format(dateFormat.date)
}

// FormatMinutes formats a date and time, up to the minutes.
func FormatMinutes(t time.Time) string {
	return t.Format(dateFormat.minutes)
}

// FormatSeconds formats a date and time, up to the seconds, with the time zone.
func FormatSeconds(t time.Time) string {
	return t.Format(dateFormat.seconds)
}
