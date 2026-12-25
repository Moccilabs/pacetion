package license

import (
	"strings"
	"testing"
	"time"
)

func TestNextEnd(t *testing.T) {
	t.Parallel()
	at := func(text string) time.Time {
		day, err := time.Parse(time.DateTime, text)
		if err != nil {
			t.Fatal(err)
		}
		return day
	}
	now := at("2026-12-25 10:00:00")
	for _, tc := range []struct {
		before time.Time
		want   string
	}{
		{time.Time{}, "2027-12-25 23:59:59"},
		{at("2027-02-01 23:59:59"), "2028-02-01 23:59:59"},
		{at("2026-12-01 23:59:59"), "2027-12-25 23:59:59"},
	} {
		if got := date(NextEnd(now, tc.before)); got != tc.want {
			t.Errorf("after %v: %s, want %s", tc.before, got, tc.want)
		}
	}
}

func TestCleanHolder(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		" Müller & Söhne  “GmbH” ":   "Müller & Söhne “GmbH”",
		"Acme\r\nBcc: x\x00\x1b[31m": "Acme Bcc: x[31m",
		"\u202eemcA\u200b":           "emcA",
		"\xffAcme":                   "Acme",
		strings.Repeat("ü", 300):     strings.Repeat("ü", 200),
		"\t\n":                       "",
	} {
		if got := CleanHolder(name); got != want {
			t.Errorf("%q became %q, want %q", name, got, want)
		}
	}
}
