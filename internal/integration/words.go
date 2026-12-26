package integration

import (
	"slices"
	"strings"
	"unicode"
)

// Fields of a work item that a column can fill. A column without one is ignored.
const (
	fieldTitle       = "title"
	fieldDescription = "description"
	fieldStatus      = "status"
	fieldPriority    = "priority"
	fieldAssignee    = "assignee"
	fieldLabels      = "labels" // the only one that several columns can fill
	fieldDueDate     = "due_date"
	fieldEstimate    = "estimate"
	fieldCycle       = "cycle"
)

// headings lists what spreadsheets call each field, in English and Indonesian. When two
// columns fit a field, the word that comes first here wins.
var headings = map[string][]string{
	fieldTitle: {"title", "judul", "summary", "task name", "nama tugas", "work item", "item name", "task", "tugas", "issue", "subject", "name", "nama",
		"item", "pekerjaan", "ringkasan", "to do", "todo"},
	fieldDescription: {"description", "deskripsi", "details", "detail", "keterangan", "rincian", "penjelasan", "notes", "note", "catatan"},
	fieldStatus:      {"status", "state", "stage", "tahap", "progress"},
	fieldPriority:    {"priority", "prioritas", "urgency", "urgensi"},
	fieldAssignee: {"assignee", "assigned to", "penanggung jawab", "ditugaskan ke", "ditugaskan kepada", "pic", "assignee email", "responsible",
		"pelaksana", "petugas", "owner", "pemilik", "person"},
	fieldLabels:   {"labels", "label", "tags", "tag", "category", "categories", "kategori", "type", "issue type", "jenis", "tipe", "area"},
	fieldDueDate:  {"due date", "due", "deadline", "tenggat", "tenggat waktu", "batas waktu", "jatuh tempo", "tanggal jatuh tempo", "target date", "end date", "tanggal selesai"},
	fieldEstimate: {"estimate", "estimasi", "story points", "story point", "points", "poin", "bobot"},
	fieldCycle:    {"cycle", "siklus", "sprint", "iteration", "iterasi"},
}

// priorityWords lists what other tools and people call each priority.
var priorityWords = map[string][]string{
	"none":   {"none", "no priority", "tidak ada", "tanpa prioritas"},
	"low":    {"low", "lowest", "minor", "trivial", "p4", "rendah", "sangat rendah"},
	"medium": {"medium", "med", "normal", "moderate", "p3", "sedang", "menengah", "biasa"},
	"high":   {"high", "major", "important", "p2", "tinggi", "penting"},
	"urgent": {"urgent", "highest", "critical", "blocker", "p0", "p1", "mendesak", "darurat", "kritis", "sangat tinggi"},
}

// suggest returns the field for each column that its name stands for, or an empty text.
func suggest(columns []string) []string {
	fields := make([]string, len(columns))
	words := make([]string, len(columns))
	for n, column := range columns {
		words[n] = key(strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return r
			}
			return ' '
		}, column))
	}
	for field, known := range headings {
		best := len(known)
		for n, word := range words {
			place := slices.Index(known, word)
			switch {
			case place < 0:
			case field == fieldLabels:
				fields[n] = field
			case place < best:
				best = place
			}
		}
		if best < len(known) {
			fields[slices.Index(words, known[best])] = field
		}
	}
	return fields
}

// priority returns the priority that a word stands for.
func priority(word string) (string, bool) {
	word = key(word)
	for name, words := range priorityWords {
		if slices.Contains(words, word) {
			return name, true
		}
	}
	return "", false
}

// key makes texts equal that people take for the same: it ignores case and extra spaces.
func key(text string) string {
	return strings.ToLower(collapse(oneLine(text)))
}

// collapse removes extra spaces.
func collapse(text string) string { return strings.Join(strings.Fields(text), " ") }

// oneLine turns line breaks and other control characters into spaces.
func oneLine(text string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text))
}

// lines keeps line breaks and tabs, and turns other control characters into spaces.
func lines(text string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return ' '
		}
		return r
	}, strings.ReplaceAll(text, "\r\n", "\n")))
}

// shorten cuts a text that is only shown.
func shorten(text string, length int) string {
	if runes := []rune(text); len(runes) > length {
		return string(runes[:length-1]) + "…"
	}
	return text
}
