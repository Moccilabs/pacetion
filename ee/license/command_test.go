package license

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// owner is somebody who sells licenses.
type owner struct {
	dir  string
	now  time.Time
	keys PublicKeys
}

func newOwner(t *testing.T) *owner {
	t.Helper()
	o := &owner{dir: t.TempDir(), now: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)}
	out, _, err := o.run("", "keygen", "-private-key", o.file("private.pem"))
	if err != nil {
		t.Fatal(err)
	}
	// The line is Go code for keys.go and, in braces, also JSON.
	var line map[string]string
	if err := json.Unmarshal([]byte("{"+strings.TrimSuffix(strings.TrimSpace(out), ",")+"}"), &line); err != nil {
		t.Fatalf("%q: %v", out, err)
	}
	o.keys = parsePublicKeys(line)
	return o
}

func (o *owner) file(name string) string { return filepath.Join(o.dir, name) }

func (o *owner) run(stdin string, args ...string) (stdout, stderr string, err error) {
	var out, problems bytes.Buffer
	err = Command{Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &problems, Now: func() time.Time { return o.now }, Keys: o.keys}.Run(args)
	return out.String(), problems.String(), err
}

func (o *owner) mustRun(t *testing.T, args ...string) License {
	t.Helper()
	out, _, err := o.run("", args...)
	if err != nil {
		t.Fatal(err)
	}
	l, _, err := parse(out, o.keys)
	if err != nil {
		t.Fatalf("the command printed %q: %v", out, err)
	}
	return l
}

func date(t time.Time) string { return t.UTC().Format(time.DateTime) }

// E14-REQ-11
func TestCreateAndExtend(t *testing.T) {
	t.Parallel()
	o := newOwner(t)
	key := o.file("private.pem")
	first := o.mustRun(t, "create", "-private-key", key, "-holder", " Acme Inc. ")
	if first.Holder != "Acme Inc." || date(first.Ends) != "2027-12-25 23:59:59" || len(first.Features) != 2 {
		t.Errorf("created %+v", first)
	}
	other := o.mustRun(t, "create", "-private-key", key, "-holder", "Other", "-until", "2027-01-31", "-features", "audit_log")
	if date(other.Ends) != "2027-01-31 23:59:59" || len(other.Features) != 1 || other.Features[0] != "audit_log" {
		t.Errorf("created %+v", other)
	}

	// Paid early: nothing of the first year is lost.
	o.now = time.Date(2027, 11, 1, 0, 0, 0, 0, time.UTC)
	second := o.mustRun(t, "extend", "-private-key", key, first.ID.String())
	if second.ID != first.ID || second.Holder != first.Holder || date(second.Ends) != "2028-12-25 23:59:59" || !second.Issued.Equal(o.now) {
		t.Errorf("extended to %+v", second)
	}
	// Paid late: the new year begins now.
	o.now = time.Date(2029, 3, 1, 0, 0, 0, 0, time.UTC)
	if third := o.mustRun(t, "extend", "-private-key", key, first.ID.String()); date(third.Ends) != "2030-03-01 23:59:59" {
		t.Errorf("extended to %+v", third)
	}

	register, err := os.ReadFile(o.file(registerName))
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for line := range strings.Lines(string(register)) {
		var e entry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		actions = append(actions, e.Action+" "+e.Holder+" "+formatDate(e.Ends))
	}
	if got := strings.Join(actions, "|"); got != "created Acme Inc. 25 Dec 2027|created Other 31 Jan 2027|extended Acme Inc. 25 Dec 2028|extended Acme Inc. 1 Mar 2030" {
		t.Errorf("the register has %s", got)
	}
	if info, err := os.Stat(o.file(registerName)); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the register is open to others: %v, %v", info.Mode(), err)
	}
}

// E14-REQ-11
func TestShow(t *testing.T) {
	t.Parallel()
	o := newOwner(t)
	text, _, err := o.run("", "create", "-private-key", o.file("private.pem"), "-holder", "Acme Inc.")
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"show", strings.TrimSpace(text)}, {"show", "-"}} {
		out, _, err := o.run(text, args...)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Acme Inc.", "Valid until: 25 Dec 2027", "saml, audit_log"} {
			if !strings.Contains(out, want) {
				t.Errorf("%v does not mention %q:\n%s", args[1:], want, out)
			}
		}
	}
	o.now = o.now.AddDate(2, 0, 0)
	if out, _, err := o.run("", "show", text); err != nil || !strings.Contains(out, "Ended on:") {
		t.Errorf("an ended license: %v\n%s", err, out)
	}
	if _, _, err := o.run("", "show", "PACETION-1.nope"); err == nil {
		t.Error("something else than a key is shown")
	}
}

// E14-REQ-11: a private key that others can read is refused, and one is never overwritten.
func TestPrivateKeyIsProtected(t *testing.T) {
	t.Parallel()
	o := newOwner(t)
	key := o.file("private.pem")
	if info, err := os.Stat(key); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the new private key is open to others: %v, %v", info.Mode(), err)
	}
	if _, _, err := o.run("", "keygen", "-private-key", key); !errors.Is(err, os.ErrExist) {
		t.Errorf("keygen over an existing file: %v", err)
	}
	for _, mode := range []os.FileMode{0o604, 0o640, 0o620, 0o644} {
		if err := os.Chmod(key, mode); err != nil {
			t.Fatal(err)
		}
		out, _, err := o.run("", "create", "-private-key", key, "-holder", "Acme")
		if err == nil || !strings.Contains(err.Error(), "chmod 600") || out != "" {
			t.Errorf("with mode %o: %v, printed %q", mode, err, out)
		}
	}
	if _, err := os.Stat(o.file(registerName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused license is in the register: %v", err)
	}
}

// A key that nobody noted would be lost for renewals and for counting.
func TestNoKeyWithoutTheRegister(t *testing.T) {
	t.Parallel()
	o := newOwner(t)
	out, _, err := o.run("", "create", "-private-key", o.file("private.pem"), "-holder", "Acme", "-register", o.file("missing/register"))
	if err == nil || out != "" {
		t.Errorf("printed %q without noting it: %v", out, err)
	}
}

func TestCommandMistakes(t *testing.T) {
	t.Parallel()
	o := newOwner(t)
	key := o.file("private.pem")
	o.mustRun(t, "create", "-private-key", key, "-holder", strings.Repeat("é", maxHolder)) // characters, not bytes, count
	id := o.mustRun(t, "create", "-private-key", key, "-holder", "Acme").ID.String()
	for _, args := range [][]string{
		{}, {"dance"}, {"create"}, {"create", "-private-key", key}, {"create", "-private-key", key, "-holder", "A", "more"},
		{"extend", "-private-key", key}, {"extend", "-private-key", key, id, id}, {"show"}, {"keygen"}, {"create", "-nope"}, {"show", "-private-key", key, "x"},
	} {
		if _, stderr, err := o.run("", args...); err != ErrUsage || !strings.Contains(stderr, "license keygen") {
			t.Errorf("%v: %v, and wrote %q", args, err, stderr)
		}
	}
	for want, args := range map[string][]string{
		"must be a date":     {"create", "-private-key", key, "-holder", "A", "-until", "tomorrow"},
		"in the past":        {"create", "-private-key", key, "-holder", "A", "-until", "2026-12-24"},
		"no paid feature":    {"create", "-private-key", key, "-holder", "A", "-features", "saml,teleport"},
		"one line":           {"create", "-private-key", key, "-holder", "A\nB"},
		"at most":            {"create", "-private-key", key, "-holder", strings.Repeat("é", maxHolder+1)},
		"no such file":       {"create", "-private-key", o.file("nothing"), "-holder", "A"},
		"already valid":      {"extend", "-private-key", key, "-until", "2027-06-01", id},
		"is not the ID":      {"extend", "-private-key", key, "Acme"},
		"has no license":     {"extend", "-private-key", key, "01900000-0000-7000-8000-000000000000"},
		"has no private key": {"create", "-private-key", o.file(registerName), "-holder", "A"},
	} {
		if _, _, err := o.run("", args...); err == nil || errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v, want %q", args, err, want)
		}
	}
}
