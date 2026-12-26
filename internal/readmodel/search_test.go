package readmodel

import (
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

func TestExcerpt(t *testing.T) {
	t.Parallel()
	filler := strings.Repeat("filler ", 60)
	for name, tc := range map[string]struct{ text, search, want string }{
		"short":                       {"One  two\n\tthree", "two", "One [two] three"},
		"nothing of it is there":      {"One two", "zebra", "One two"},
		"empty":                       {"", "zebra", ""},
		"the end is cut off":          {"Start " + filler, "start", "[Start] " + strings.TrimSpace(filler[:114]) + "…"},
		"the place with most words":   {"alpha " + filler + "here are alpha and beta together " + filler, "beta alpha", "…filler filler here are [alpha] and [beta] together " + strings.TrimSpace(filler[:73]) + "…"},
		"at the end":                  {filler + "last alpha", "alp", "…filler filler last [alp]ha"},
		"upper case, longer or not":   {"ÉTÉ İstanbul ẞ", "été", "[ÉTÉ] İstanbul ẞ"},
		"an accent of its own":        {"Cafe\u0301 au lait", "cafe", "[Cafe\u0301] au lait"},
		"beyond the first plane":      {"🎉🎉 party 🎉 time", "time", "🎉🎉 party 🎉 [time]"},
		"a word longer than the line": {strings.Repeat("a", 300) + " b", "a", "[a]" + strings.Repeat("a", 119) + "…"},
		"the longest term wins":       {"empty", "e empty emp", "[empty]"},
		"no HTML":                     {"<b>bold</b> &amp;", "b bold", "<[b]>[bold]</[b]> &amp;"},
	} {
		got := excerptAround(tc.text, searchTerms(tc.search))
		units := utf16.Encode([]rune(got.Text))
		var marked strings.Builder
		at := 0
		for _, m := range got.Matches {
			marked.WriteString(string(utf16.Decode(units[at:m.Start])) + "[" + string(utf16.Decode(units[m.Start:m.End])) + "]")
			at = m.End
		}
		marked.WriteString(string(utf16.Decode(units[at:])))
		if marked.String() != tc.want {
			t.Errorf("%s:\n%s\nwant:\n%s", name, marked.String(), tc.want)
		}
		if n := utf8.RuneCountInString(got.Text); n > excerptLength+2 {
			t.Errorf("%s: %d characters", name, n)
		}
	}
}
