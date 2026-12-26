package storage

import (
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxName is the length of the longest name, in characters.
const maxName = 200

// CleanName returns the name under which people see a file again. It is never part of a path on the
// server. Folders, line breaks and characters that change the direction of the text are gone,
// because they can make a name look like another one.
func CleanName(name string) string {
	name = strings.ToValidUTF8(name, "\uFFFD")
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	name = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, name)
	name = shorten(strings.TrimSpace(name))
	if strings.Trim(name, ". ") == "" { // NameInFolder would leave nothing of it
		return "file"
	}
	return name
}

// shorten keeps the ending, which says what the file is.
func shorten(name string) string {
	if utf8.RuneCountInString(name) <= maxName {
		return name
	}
	ending := path.Ext(name)
	if utf8.RuneCountInString(ending) > 20 {
		ending = ""
	}
	start := []rune(strings.TrimSuffix(name, ending))
	return strings.TrimSpace(string(start[:maxName-utf8.RuneCountInString(ending)])) + ending
}

// NameInFolder returns a name that every system can unpack.
func NameInFolder(name string) string {
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, CleanName(name))
	name = strings.TrimRight(name, ". ")
	// 200 characters of another script are longer than file systems allow.
	for len(name) > 240 {
		ending := path.Ext(name)
		if len(ending) > 40 {
			ending = ""
		}
		start := strings.TrimSuffix(name, ending)
		_, size := utf8.DecodeLastRuneInString(start)
		name = start[:len(start)-size] + ending
	}
	base, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch base = strings.TrimSpace(base); {
	case base == "CON", base == "PRN", base == "AUX", base == "NUL",
		len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '0' && base[3] <= '9':
		return "_" + name
	}
	return name
}
