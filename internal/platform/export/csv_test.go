package export

import (
	"slices"
	"strings"
	"testing"
)

// E03-REQ-16
func TestNeutralize(t *testing.T) {
	for value, want := range map[string]string{
		"": "", "x": "x", "a=b": "a=b", "'x": "'x", "'": "'", "'tis": "'tis", "5": "5",
		"=1+1": "'=1+1", "+1": "'+1", "-1": "'-1", "@SUM(A1)": "'@SUM(A1)", "\tx": "'\tx", "\r=x": "'\r=x", "\nx": "'\nx",
		"'=1": "''=1", "''-x": "'''-x",
	} {
		got := Neutralize(value)
		if got != want {
			t.Errorf("%q becomes %q, want %q", value, got, want)
		}
		if back := Original(got); back != value {
			t.Errorf("%q comes back as %q", value, back)
		}
	}
}

func TestCSV(t *testing.T) {
	var b strings.Builder
	w := NewCSV(&b, ';')
	if err := w.Header([]string{"Name", "Points"}); err != nil {
		t.Fatal(err)
	}
	minus := int32(-5)
	for _, row := range [][]Cell{{Text("-5"), Number(&minus)}, {Text("a;b\n\"c\""), Number(nil)}} {
		if err := w.Write(row...); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if want := "\uFEFFName;Points\r\n'-5;-5\r\n\"a;b\r\n\"\"c\"\"\";\r\n"; b.String() != want {
		t.Errorf("wrote %q, want %q", b.String(), want)
	}
}

func TestNames(t *testing.T) {
	for _, names := range [][]string{
		nil, {"Bug"}, {"Bug", "Web design"}, {"a,b", "c;d"}, {`"quoted"`}, {`say "hi"`, `x, "y"`}, {`"`}, {`","`, "z"}, {"-minus", "'q"},
	} {
		if got := SplitNames(JoinNames(names)); !slices.Equal(got, names) {
			t.Errorf("%q comes back as %q", names, got)
		}
	}
	for cell, want := range map[string][]string{
		"a, b;c\nd": {"a", "b", "c", "d"}, " ,; ": nil, `5" pipe, b`: {`5" pipe`, "b"}, `"a" b, c`: {`"a" b`, "c"}, `"open, b`: {`"open`, "b"},
		`"a" ; "b"`: {"a", "b"},
	} {
		if got := SplitNames(cell); !slices.Equal(got, want) {
			t.Errorf("%q has the names %q, want %q", cell, got, want)
		}
	}
}

func TestFolder(t *testing.T) {
	for identifier, want := range map[string]string{"WEB": "WEB", "CON": "CON_", "COM1": "COM1_", "LPT9": "LPT9_", "COM": "COM", "COM12": "COM12", "COLT1": "COLT1", "M1": "M1"} {
		if got := Folder(identifier); got != want {
			t.Errorf("the folder of %s is %s, want %s", identifier, got, want)
		}
	}
}
