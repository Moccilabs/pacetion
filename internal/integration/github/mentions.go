package github

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxMentions is how many work items one pull request can name.
const maxMentions = 20

var (
	// codes also finds much that is none, such as UTF-8. Only the identifiers of the project count.
	codes = regexp.MustCompile(`([A-Za-z][A-Za-z0-9]{1,5})-([1-9][0-9]{0,8})`)
	// completing stands directly before a code: "Fixes WEB-1, WEB-2" completes only the first one, as
	// on GitHub. A code can be the text of a link.
	completing = regexp.MustCompile(`(?i)(?:^|[^\pL\pN_])(?:fixes|closes|resolves):?\s+\[?$`)
	// comments are not visible on GitHub. Templates for pull requests explain themselves in them.
	comments = regexp.MustCompile(`(?s)<!--.*?-->`)
)

// mention is a work item that a pull request names.
type mention struct {
	Number    int32
	Completes bool
}

// mentions finds the work items of the project with these identifiers, each one once. Those that the
// pull request completes come first, so that they are the last ones to be left out.
func mentions(identifiers []string, title, body, branch string) []mention {
	known := make(map[string]bool, len(identifiers))
	for _, identifier := range identifiers {
		known[strings.ToUpper(identifier)] = true
	}
	var found []mention
	look := func(text string, completes bool) {
		for _, at := range codes.FindAllStringSubmatchIndex(text, -1) {
			before, _ := utf8.DecodeLastRuneInString(text[:at[0]])
			after, _ := utf8.DecodeRuneInString(text[at[1]:])
			if isPartOfWord(before) || isPartOfWord(after) || !known[strings.ToUpper(text[at[2]:at[3]])] {
				continue
			}
			number, err := strconv.ParseInt(text[at[4]:at[5]], 10, 32)
			if err != nil {
				continue
			}
			m := mention{Number: int32(number), Completes: completes && completing.MatchString(text[max(0, at[0]-100):at[0]])}
			if n := slices.IndexFunc(found, func(other mention) bool { return other.Number == m.Number }); n >= 0 {
				found[n].Completes = found[n].Completes || m.Completes
				continue
			}
			found = append(found, m)
		}
	}
	look(title, true)
	look(comments.ReplaceAllString(body, " "), true)
	look(branch, false) // a branch is a name, and no sentence
	slices.SortStableFunc(found, func(a, b mention) int {
		switch {
		case a.Completes == b.Completes:
			return 0
		case a.Completes:
			return -1
		}
		return 1
	})
	return found[:min(len(found), maxMentions)]
}

func isPartOfWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
