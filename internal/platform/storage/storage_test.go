package storage

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

func text(s string) func(io.Writer) error {
	return func(w io.Writer) error {
		_, err := io.WriteString(w, s)
		return err
	}
}

func list(t *testing.T, d *Disk, prefix string) []string {
	t.Helper()
	names, err := d.List("exports", prefix)
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func TestDisk(t *testing.T) {
	d := NewDisk(filepath.Join(t.TempDir(), "data"))
	if names := list(t, d, ""); len(names) != 0 {
		t.Errorf("a new folder has %q", names)
	}
	for _, name := range []string{"exports/a-1.zip", "exports/a-2.zip", "exports/b-1.zip"} {
		if size, err := d.Create(t.Context(), name, text(name)); err != nil || size != int64(len(name)) {
			t.Fatalf("size %d, %v", size, err)
		}
	}
	f, err := d.Open("exports/a-2.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if content, err := io.ReadAll(f); err != nil || string(content) != "exports/a-2.zip" {
		t.Errorf("read %q, %v", content, err)
	}
	if info, err := os.Stat(filepath.Join(d.dir, "exports/a-1.zip")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("others can read it: %v, %v", info.Mode(), err)
	}
	if names := list(t, d, "a-"); !slices.Equal(names, []string{"exports/a-1.zip", "exports/a-2.zip"}) {
		t.Errorf("listed %q", names)
	}
	for range 2 {
		if err := d.Delete("exports/a-1.zip"); err != nil {
			t.Error(err)
		}
	}
	if _, err := d.Open("exports/a-1.zip"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a deleted file: %v", err)
	}
	for _, name := range []string{"../x", "/etc/passwd", "exports/../../x", "", "."} {
		if _, err := d.Create(t.Context(), name, text("x")); err == nil {
			t.Errorf("wrote to %q", name)
		}
		if f, err := d.Open(name); err == nil || f != nil {
			t.Errorf("opened %q", name)
		}
	}
}

// There is never half of a file with a proper name.
func TestUnfinishedFiles(t *testing.T) {
	d := NewDisk(t.TempDir())
	broken := errors.New("broken")
	_, err := d.Create(t.Context(), "exports/a", func(w io.Writer) error {
		if err := text("half")(w); err != nil {
			return err
		}
		if _, err := d.Open("exports/a"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("open while it is written: %v", err)
		}
		if names := list(t, d, "a"); len(names) != 1 {
			t.Errorf("listed %q", names) // so that it can be deleted after a crash
		}
		return broken
	})
	if !errors.Is(err, broken) || len(list(t, d, "")) != 0 {
		t.Errorf("%v, left %q", err, list(t, d, ""))
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.Create(ctx, "exports/a", text("x")); !errors.Is(err, context.Canceled) || len(list(t, d, "")) != 0 {
		t.Errorf("%v after its end", err)
	}
}

func TestTemporaryFile(t *testing.T) {
	d := NewDisk(filepath.Join(t.TempDir(), "data"))
	f, err := d.Temporary("exports")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if names := list(t, d, ""); len(names) != 0 {
		t.Errorf("it has the name %q", names)
	}
	if err := text("hello")(f); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(1, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if content, err := io.ReadAll(f); err != nil || string(content) != "ello" {
		t.Errorf("read %q, %v", content, err)
	}
	if f, err := d.Temporary("../x"); err == nil || f != nil {
		t.Error("made a file outside the folder")
	}
}

func TestIsFull(t *testing.T) {
	// The kernel has a device that is always full.
	f, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	if err := text("x")(f); !IsFull(err) {
		t.Errorf("%v is not recognized", err)
	}
	if IsFull(syscall.EACCES) || IsFull(nil) {
		t.Error("something else is recognized")
	}
}
