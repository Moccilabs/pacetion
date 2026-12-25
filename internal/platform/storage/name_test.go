package storage

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// E08-REQ-05
func TestNames(t *testing.T) {
	long := strings.Repeat("a", 300)
	dots := strings.Repeat(".", 200) + strings.Repeat(" ", 30) + "a" // cut off before the letter
	for given, want := range map[string]struct{ clean, inFolder string }{
		"report.pdf":              {"report.pdf", "report.pdf"},
		"../../etc/passwd":        {"passwd", "passwd"},
		`C:\Users\maya\plan.docx`: {"plan.docx", "plan.docx"},
		"..":                      {"file", "file"},
		"../":                     {"file", "file"},
		"":                        {"file", "file"},
		" \t ":                    {"file", "file"},
		". .":                     {"file", "file"},
		dots:                      {"file", "file"},
		"a\r\nSet-Cookie: x":      {"a  Set-Cookie: x", "a  Set-Cookie_ x"},
		"a\x00b\x1b[31m.txt":      {"ab[31m.txt", "ab[31m.txt"},
		"invoice\u202Efdp.exe":    {"invoicefdp.exe", "invoicefdp.exe"},
		"レポート 📎.pdf":              {"レポート 📎.pdf", "レポート 📎.pdf"},
		"تقرير.pdf":               {"تقرير.pdf", "تقرير.pdf"},
		"bad\xffutf8":             {"bad\uFFFDutf8", "bad\uFFFDutf8"},
		".gitignore":              {".gitignore", ".gitignore"},
		"nul.txt":                 {"nul.txt", "_nul.txt"},
		"COM1":                    {"COM1", "_COM1"},
		`what? "yes" <b>|*.md`:    {`what? "yes" <b>|*.md`, "what_ _yes_ _b___.md"},
		"end. ":                   {"end.", "end"},
		long + ".pdf":             {long[:196] + ".pdf", long[:196] + ".pdf"},
		long:                      {long[:200], long[:200]},
		"x." + long:               {("x." + long)[:200], ("x." + long)[:200]},
	} {
		if got := CleanName(given); got != want.clean {
			t.Errorf("CleanName(%q) = %q, want %q", given, got, want.clean)
		}
		if got := nameInFolder(given); got != want.inFolder {
			t.Errorf("nameInFolder(%q) = %q, want %q", given, got, want.inFolder)
		}
	}
	name := nameInFolder(strings.Repeat("資", 300) + ".pdf")
	if len(name) > 240 || !utf8.ValidString(name) || !strings.HasSuffix(name, "資.pdf") {
		t.Errorf("%d bytes: %q", len(name), name)
	}
}
