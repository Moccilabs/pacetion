package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Moccilabs/pacetion/internal/platform/s3test"
)

// onEveryDriver runs a test for each place where contents can be. E08-REQ-06
func onEveryDriver(t *testing.T, test func(t *testing.T, d driver)) {
	t.Run("disk", func(t *testing.T) {
		t.Parallel()
		test(t, diskDriver{NewDisk(filepath.Join(t.TempDir(), "data"))})
	})
	t.Run("s3", func(t *testing.T) {
		t.Parallel()
		d, err := newS3(S3Config(s3test.New(t)))
		if err != nil {
			t.Fatal(err)
		}
		if err := d.check(t.Context()); err != nil {
			t.Fatal(err)
		}
		test(t, d)
	})
}

func readAll(t *testing.T, d driver, name string) []byte {
	t.Helper()
	f, err := d.open(t.Context(), name)
	if err != nil {
		t.Fatalf("open %s: %v", name, err)
	}
	defer f.Close()
	content, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func namesIn(t *testing.T, d driver, folder string) []string {
	t.Helper()
	names := []string{}
	if err := d.each(t.Context(), folder, func(some []string) error {
		names = append(names, some...)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func TestDrivers(t *testing.T) {
	t.Parallel()
	onEveryDriver(t, func(t *testing.T, d driver) {
		if folders, err := d.folders(t.Context(), "files"); err != nil || len(folders) != 0 {
			t.Errorf("an empty storage has the folders %q, %v", folders, err)
		}
		// Empty, small, exactly one part of an upload to S3, and several.
		large := bytes.Repeat([]byte("0123456789abcdef"), (2*partSize+4096)/16)
		contents := map[string][]byte{"files/a/1": {}, "files/a/2": []byte("small"), "files/b/3": large[:partSize], "files/b/4": large}
		for name, content := range contents {
			// Without a size, as uploads come.
			size, err := d.put(t.Context(), name, io.MultiReader(bytes.NewReader(content)))
			if err != nil || size != int64(len(content)) {
				t.Fatalf("put %s: %d, %v", name, size, err)
			}
			if got := readAll(t, d, name); !bytes.Equal(got, content) {
				t.Errorf("%s has %d bytes that differ, want %d", name, len(got), len(content))
			}
		}
		if folders, err := d.folders(t.Context(), "files"); err != nil || !slices.Equal(slices.Sorted(slices.Values(folders)), []string{"a", "b"}) {
			t.Errorf("folders %q, %v", folders, err)
		}
		for _, folder := range []string{"files/a", "files/none"} { // what is in a folder protects it
			if err := d.removeFolder(folder); err != nil {
				t.Errorf("removeFolder %s: %v", folder, err)
			}
		}
		if got := namesIn(t, d, "files/a"); !slices.Equal(got, []string{"files/a/1", "files/a/2"}) {
			t.Errorf("files/a has %q", got)
		}
		if got := namesIn(t, d, "files/none"); len(got) != 0 {
			t.Errorf("a folder that is not there has %q", got)
		}

		// Browsers ask for parts of a file.
		f, err := d.open(t.Context(), "files/b/4")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if end, err := f.Seek(0, io.SeekEnd); err != nil || end != int64(len(large)) {
			t.Errorf("the end is at %d, %v", end, err)
		}
		if _, err := f.Seek(partSize+3, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		part := make([]byte, 5)
		if _, err := io.ReadFull(f, part); err != nil || string(part) != "34567" {
			t.Errorf("read %q from the middle, %v", part, err)
		}

		if f, err := d.open(t.Context(), "files/a/9"); !errors.Is(err, fs.ErrNotExist) || f != nil {
			t.Errorf("a missing file: %v", err)
		}
		for range 2 { // twice is fine
			if err := d.remove(t.Context(), "files/a/2"); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := d.open(t.Context(), "files/a/2"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("a removed file: %v", err)
		}
	})
}

// brokenAfter is a connection that breaks. io.ErrUnexpectedEOF is what the server of Go says then.
func brokenAfter(content []byte) io.Reader {
	return &source{r: io.MultiReader(bytes.NewReader(content), errReader{io.ErrUnexpectedEOF})}
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

// E08-REQ-08: there is never a part of a file, however large the part is.
func TestBrokenUploadsLeaveNothing(t *testing.T) {
	t.Parallel()
	onEveryDriver(t, func(t *testing.T, d driver) {
		for _, size := range []int{0, 100, partSize, partSize + 1, 2*partSize + 100} {
			if _, err := d.put(t.Context(), "files/a/1", brokenAfter(make([]byte, size))); err == nil {
				t.Errorf("stored an upload that broke off after %d bytes", size)
			}
			if got := namesIn(t, d, "files/a"); len(got) != 0 {
				t.Errorf("%q is left after %d bytes", got, size)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		if _, err := d.put(ctx, "files/a/2", io.MultiReader(bytes.NewReader(make([]byte, partSize+1)), funcReader(func() { cancel() }), bytes.NewReader(make([]byte, 2*partSize)))); err == nil {
			t.Error("stored an upload that was cancelled")
		}
		if got := namesIn(t, d, "files/a"); len(got) != 0 {
			t.Errorf("%q is left of a cancelled upload", got)
		}
	})
}

// funcReader calls itself in the middle of a content.
type funcReader func()

func (f funcReader) Read([]byte) (int, error) { f(); return 0, io.EOF }

// What a process leaves that was killed during an upload can be found and removed.
func TestAbandonedUploads(t *testing.T) {
	t.Parallel()
	onEveryDriver(t, func(t *testing.T, d driver) {
		switch d := d.(type) {
		case diskDriver:
			dir, _ := d.path("files/a")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "1"+unfinished), []byte("half"), 0o600); err != nil {
				t.Fatal(err)
			}
		case *s3Driver:
			core := s3Core(d)
			id, err := core.NewMultipartUpload(t.Context(), d.bucket, "files/a/1", s3Options)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := core.PutObjectPart(t.Context(), d.bucket, "files/a/1", id, 1, strings.NewReader("half"), 4, s3PartOptions); err != nil {
				t.Fatal(err)
			}
		}
		if folders, err := d.folders(t.Context(), "files"); err != nil || !slices.Equal(folders, []string{"a"}) {
			t.Errorf("folders %q, %v", folders, err)
		}
		if got := namesIn(t, d, "files/a"); !slices.Equal(got, []string{"files/a/1"}) {
			t.Errorf("found %q", got)
		}
		if _, err := d.open(t.Context(), "files/a/1"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("half of a file can be opened: %v", err)
		}
		if err := d.remove(t.Context(), "files/a/1"); err != nil {
			t.Fatal(err)
		}
		if got := namesIn(t, d, "files/a"); len(got) != 0 {
			t.Errorf("%q is left", got)
		}
	})
}

// E08-REQ-06: whatever is wrong with S3, the answer is that it is not available.
func TestS3Failures(t *testing.T) {
	t.Parallel()
	try := func(t *testing.T, cfg S3Config) {
		t.Helper()
		d, err := newS3(cfg)
		if err != nil {
			t.Fatal(err)
		}
		_, put := d.put(t.Context(), "files/a/1", strings.NewReader("x"))
		_, open := d.open(t.Context(), "files/a/1")
		_, folders := d.folders(t.Context(), "files")
		for what, err := range map[string]error{
			"check": d.check(t.Context()), "put": put, "open": open, "remove": d.remove(t.Context(), "files/a/1"), "folders": folders,
			"each": d.each(t.Context(), "files/a", func([]string) error { return nil }),
		} {
			if !errors.Is(err, ErrUnavailable) {
				t.Errorf("%s: %v", what, err)
			}
		}
	}
	base := S3Config{Region: "us-east-1", Bucket: "files", AccessKey: "a", SecretKey: "secretsecret"}
	t.Run("nobody listens", func(t *testing.T) {
		t.Parallel()
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		cfg := base
		cfg.Endpoint = &url.URL{Scheme: "http", Host: l.Addr().String()}
		_ = l.Close()
		begun := time.Now()
		try(t, cfg)
		if took := time.Since(begun); took > 30*time.Second {
			t.Errorf("it took %s to give up", took)
		}
	})
	t.Run("no bucket", func(t *testing.T) {
		t.Parallel()
		cfg := S3Config(s3test.New(t))
		cfg.Bucket += "-other"
		try(t, cfg)
	})
	t.Run("wrong key", func(t *testing.T) {
		t.Parallel()
		cfg := S3Config(s3test.New(t))
		cfg.SecretKey += "x"
		try(t, cfg)
	})
	for name, tc := range map[string]struct {
		status int
		code   string
	}{"full": {http.StatusInsufficientStorage, "x"}, "over the quota": {http.StatusForbidden, "QuotaExceeded"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, err := newS3(func() S3Config {
				cfg := base
				cfg.Endpoint = answering(t, tc.status, tc.code)
				return cfg
			}())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.put(t.Context(), "files/a/1", strings.NewReader("x")); !IsFull(err) {
				t.Errorf("%v does not say that it is full", err)
			}
		})
	}
}
