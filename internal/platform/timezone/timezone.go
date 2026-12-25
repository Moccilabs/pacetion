// Package timezone checks names of timezones.
package timezone

import (
	"regexp"
	"time"
	_ "time/tzdata" // so that the answer does not depend on what the server has installed
)

// UTC is what applies until someone chooses.
const UTC = "UTC"

const maxLength = 64

// Installed copies of the database contain more than timezones, such as posix/UTC and
// localtime. Browsers know none of these, and fail when they have to show a time in one.
var pattern = regexp.MustCompile(`^[A-Z][A-Za-z0-9_+-]*(/[A-Za-z0-9_+-]+)*$`)

// Valid reports whether the name is in the IANA database, such as Asia/Jakarta.
func Valid(name string) bool {
	if len(name) > maxLength || !pattern.MatchString(name) || name == "Local" || name == "Factory" {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}
