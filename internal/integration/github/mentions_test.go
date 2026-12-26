package github

import (
	"fmt"
	"strings"
	"testing"
)

func TestMentions(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		title, body, branch, want string
	}{
		"nothing":            {"Update README", "See UTF-8 and API-1", "main", ""},
		"title":              {"WEB-1: Add a button", "", "", "1"},
		"body":               {"", "This is for WEB-12.", "", "12"},
		"branch":             {"", "", "maya/web-7-add-a-button", "7"},
		"branch with _":      {"", "", "feature_WEB-7_button", "7"},
		"former identifier":  {"OLD-3", "", "", "3"},
		"same one twice":     {"WEB-1 and OLD-1", "web-1", "web-1", "1"},
		"several":            {"WEB-1, WEB-2", "WEB-3", "", "1 2 3"},
		"part of a word":     {"XWEB-1 WEB-1a ÄWEB-2 WEB-1ß MYSWEB-3 WEB-01 WEB-0", "", "", ""},
		"long number":        {"WEB-1234567890 WEB-999999999", "", "", "999999999"},
		"address":            {"", "https://pacetion.example.com/acme/WEB-4?x=1", "", "4"},
		"fixes":              {"", "Fixes WEB-1", "", "1!"},
		"closes":             {"", "This closes: web-1.", "", "1!"},
		"resolves":           {"RESOLVES WEB-1", "", "", "1!"},
		"on the next line":   {"", "Fixes\r\nWEB-1", "", "1!"},
		"link":               {"", "Fixes [WEB-1](https://pacetion.example.com/acme/WEB-1)", "", "1!"},
		"only the first":     {"", "Fixes WEB-1, WEB-2", "", "1! 2"},
		"each with a word":   {"", "Fixes WEB-1, closes WEB-2", "", "1! 2!"},
		"completing first":   {"WEB-1", "WEB-2. Fixes WEB-3", "", "3! 1 2"},
		"once is enough":     {"WEB-1", "Fixes WEB-1. See WEB-1", "", "1!"},
		"no other words":     {"Fix WEB-1, fixed WEB-2, prefixes WEB-3, fixesWEB-4", "", "", "1 2 3"},
		"not from a branch":  {"", "", "fixes WEB-1", "1"},
		"hidden in comments": {"", "<!-- For example:\nFixes WEB-9 -->\nCloses WEB-1", "", "1!"},
	} {
		var got []string
		for _, m := range mentions([]string{"WEB", "OLD"}, tc.title, tc.body, tc.branch) {
			text := fmt.Sprint(m.Number)
			if m.Completes {
				text += "!"
			}
			got = append(got, text)
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%s: %v, want %s", name, got, tc.want)
		}
	}
}

func TestMentionsHaveALimit(t *testing.T) {
	t.Parallel()
	var body strings.Builder
	for n := range 200 {
		fmt.Fprintf(&body, "API-%d WEB-%d ", n+1, n+1)
	}
	found := mentions([]string{"WEB"}, "", body.String()+"Fixes WEB-500", "")
	if len(found) != maxMentions || found[0] != (mention{500, true}) || found[1].Number != 1 {
		t.Errorf("found %v", found)
	}
}
