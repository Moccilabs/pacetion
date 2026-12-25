package csvfile

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func read(t *testing.T, data string) *File {
	t.Helper()
	file, err := Read([]byte(data))
	if err != nil {
		t.Fatalf("Read(%q): %v", data, err)
	}
	return file
}

// E03-REQ-01: a European Excel writes semicolons, a byte order mark, CRLF, and line breaks inside quotes.
func TestReadExcelFile(t *testing.T) {
	t.Parallel()
	file := read(t, "\uFEFFTitel;Notiz;Fällig\r\n\"Kopf, Fuß\";\"Zeile 1\r\nZeile \"\"2\"\"; mehr\";12.01.2027\r\nZweite;;\r\n")
	if file.Delimiter != ';' || !reflect.DeepEqual(file.Columns, []string{"Titel", "Notiz", "Fällig"}) {
		t.Errorf("delimiter %q, columns %q", file.Delimiter, file.Columns)
	}
	want := []Row{{2, []string{"Kopf, Fuß", "Zeile 1\nZeile \"2\"; mehr", "12.01.2027"}}, {3, []string{"Zweite", "", ""}}}
	if !reflect.DeepEqual(file.Rows, want) {
		t.Errorf("rows %+v, want %+v", file.Rows, want)
	}
}

// E03-REQ-01
func TestDelimiter(t *testing.T) {
	t.Parallel()
	for data, want := range map[string]rune{
		"a,b\n1,2":                          ',',
		"a;b\n1;2":                          ';',
		"a\tb\n1\t2":                        '\t',
		"Title\nOnly one column":            ',',
		"Title;Note\nx;one, two\ny;a, b, c": ';',
		"Title, short;Status\nx;Done":       ';',
		"a,b\n\"x;y;z\",2":                  ',',
		"\"a\";\"b\"\n\"1,5\";\"2\"":        ';',
		"Title\tNote; more\nx\ty":           '\t',
	} {
		if got := read(t, data).Delimiter; got != want {
			t.Errorf("%q is separated by %q, want %q", data, got, want)
		}
	}
}

// Row numbers are the ones that people see in their spreadsheet.
func TestRowNumbers(t *testing.T) {
	t.Parallel()
	file := read(t, "Title,Note\nfirst,\"two\nlines\"\n\n\nlast,x\n,\nshort\nlong,1,2\nfits,1,,\n")
	got := ""
	for _, row := range file.Rows {
		got += fmt.Sprintf("%d%q ", row.Number, row.Cells)
	}
	if want := `2["first" "two\nlines"] 5["last" "x"] 6["" ""] 7["short" ""] 8["long" "1" "2"] 9["fits" "1"] `; got != want {
		t.Errorf("rows %s\nwant %s", got, want)
	}
}

// E03-REQ-02
func TestRefusedFiles(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ data, code string }{
		"empty":            {"", "import_file_empty"},
		"only white space": {"\uFEFF \r\n\r\n", "import_file_empty"},
		"an XLSX file":     {"PK\x03\x04\x14\x00\x06\x00", "import_not_csv"},
		"binary":           {"Title\n\x00\x01\x02", "import_not_csv"},
		"PDF":              {"%PDF-1.7\nstuff", "import_not_csv"},
		"Latin-1":          {"Title\nK\xf6ln", "import_not_utf8"},
		"UTF-16":           {"\xff\xfeT\x00i\x00", "import_not_utf8"},
		"too large":        {"Title\n" + strings.Repeat("a", MaxBytes), "import_file_too_large"},
		"too many rows":    {"Title\n" + strings.Repeat("a\n", MaxRows+1), "import_too_many_rows"},
		"no rows":          {"Title,Status\n", "import_no_rows"},
		"no name":          {"Title,,Status\na,b,c", "import_column_without_name"},
		"the same twice":   {"Title,Status, title \na,b,c", "import_column_twice"},
		"many columns":     {strings.Repeat("a,", maxColumns) + "\n", "import_too_many_columns"},
		"open quotes":      {"Title,Note\na,b\nc,\"never closed\nd,e\n", "import_quotes"},
	} {
		_, err := Read([]byte(tc.data))
		var problem *Error
		if !errors.As(err, &problem) || problem.Code != tc.code {
			t.Errorf("%s: %v, want %s", name, err, tc.code)
		} else if problem.Message == "" {
			t.Errorf("%s has no message", name)
		}
	}
	if _, err := Read([]byte("Title,Note\na,b\nc,\"never closed\nd,e\n")); !strings.Contains(err.Error(), "Line 3") {
		t.Errorf("the message does not name the line: %v", err)
	}
	if file := read(t, "Title\n"+strings.Repeat("a\n", MaxRows)); len(file.Rows) != MaxRows {
		t.Errorf("%d rows", len(file.Rows))
	}
}

// E03-REQ-06
func TestDates(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		value string
		order Order
		want  string // empty: not a date
	}{
		{"2027-01-12", Unknown, "2027-01-12"},
		{" 2027/1/2 ", MonthFirst, "2027-01-02"},
		{"2027-01-12T09:30:00Z", Unknown, "2027-01-12"},
		{"12/01/2027", DayFirst, "2027-01-12"},
		{"12/01/2027", MonthFirst, "2027-12-01"},
		{"12/01/2027", Unknown, ""},
		{"5.5.2027", Unknown, "2027-05-05"},
		{"4.1.27", DayFirst, "2027-01-04"},
		{"1-31-2027 00:00", MonthFirst, "2027-01-31"},
		{"31/01/2027", MonthFirst, ""},
		{"30/02/2027", DayFirst, ""},
		{"29/02/2028", DayFirst, "2028-02-29"},
		{"2027-13-01", Unknown, ""},
		{"0000-01-01", Unknown, ""},
		{"12/01-2027", DayFirst, ""},
		{"1/2/345", DayFirst, ""},
		{"next friday", DayFirst, ""},
		{"", DayFirst, ""},
	} {
		got, ok := ParseDate(tc.value, tc.order)
		if ok != (tc.want != "") || ok && got.Format(time.DateOnly) != tc.want {
			t.Errorf("ParseDate(%q, %q) = %v, %v, want %q", tc.value, tc.order, got, ok, tc.want)
		}
	}
	for _, tc := range []struct {
		values []string
		order  Order
		ask    bool
	}{
		{[]string{"04/01/2027", "2027-01-31", "soon", ""}, Unknown, true},
		{[]string{"04/01/2027", "31/01/2027"}, DayFirst, false},
		{[]string{"04/01/2027", "01/31/2027"}, MonthFirst, false},
		{[]string{"13/01/2027", "01/13/2027"}, Unknown, true},
		{[]string{"2027-01-04", "5/5/2027"}, Unknown, false},
		{[]string{"04/01/2027", "99/99/2027"}, Unknown, true},
		{nil, Unknown, false},
	} {
		if order, ask := FindOrder(tc.values); order != tc.order || ask != tc.ask {
			t.Errorf("FindOrder(%q) = %q, %v", tc.values, order, ask)
		}
	}
}

// E03-REQ-10
func TestWriteIsSafeAndCanBeReadAgain(t *testing.T) {
	t.Parallel()
	rows := [][]string{{"Title", "Note"}, {"=HYPERLINK(\"http://x\")", "-1"}, {"+62", "@cmd"}, {"\ttab", "two\nlines; \"quoted\""}, {"'quoted'", ""}}
	out, err := Write(';', rows)
	if err != nil {
		t.Fatal(err)
	}
	if text := string(out); !strings.HasPrefix(text, "\uFEFFTitle;Note\r\n\"'=HYPERLINK") || !strings.Contains(text, "\n'+62;'@cmd\r\n") {
		t.Errorf("wrote %q", text)
	}
	file := read(t, string(out))
	for n, row := range file.Rows {
		if !reflect.DeepEqual(row.Cells, rows[n+1]) {
			t.Errorf("row %d is read as %q, want %q", n, row.Cells, rows[n+1])
		}
	}
}

func FuzzRead(f *testing.F) {
	for _, seed := range []string{
		"a,b\n1,2\n", "\uFEFFa;b\r\n\"x\r\ny\";2\r\n", "a\tb\n\n\n1\t2\t3", "\"", "a\r\rb", "a,a\n", "a\n\"\"\"\"\n", ",\n,", "a\n'=x\n", "a\n\r\n\n \n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		file, err := Read(data)
		if err != nil {
			var problem *Error
			if !errors.As(err, &problem) {
				t.Fatalf("not an error for people: %v", err)
			}
			return
		}
		if len(file.Columns) == 0 || len(file.Rows) == 0 {
			t.Fatal("accepted a file without columns or rows")
		}
		lines, before := strings.Count(string(data), "\n")+1, 1
		for _, row := range file.Rows {
			if row.Number <= before || row.Number > lines {
				t.Fatalf("row %d follows row %d in a file with %d lines", row.Number, before, lines)
			}
			before = row.Number
			if len(row.Cells) < len(file.Columns) {
				t.Fatalf("row %d has %d cells for %d columns", row.Number, len(row.Cells), len(file.Columns))
			}
			for _, cell := range row.Cells {
				if !utf8.ValidString(cell) || strings.Contains(cell, "\x00") {
					t.Fatalf("row %d has %q, which cannot be stored", row.Number, cell)
				}
				_, _ = ParseDate(cell, DayFirst)
			}
		}
		_, _ = FindOrder(file.Rows[0].Cells)
	})
}
