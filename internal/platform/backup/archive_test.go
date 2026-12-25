package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Moccilabs/pacetion/internal/platform/db"
)

const testKey = "test-key-test-key-test-key-test-key"

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func testManifest(t *testing.T) Manifest {
	t.Helper()
	latest, err := db.LatestSchema()
	if err != nil {
		t.Fatal(err)
	}
	return Manifest{Format: archiveFormat, AppVersion: "0.1.0", SchemaVersion: latest,
		CreatedAt: time.Now().UTC().Truncate(time.Second), KeyFingerprint: keyFingerprint(testKey)}
}

// goodArchive is what `backup` writes for a data folder with two files.
func goodArchive(t *testing.T) []byte {
	t.Helper()
	data := t.TempDir()
	write(t, filepath.Join(data, "dump"), strings.Repeat("database ", 1000))
	write(t, filepath.Join(data, "files/ab/one"), "first file")
	write(t, filepath.Join(data, "files/two"), "")
	write(t, filepath.Join(data, "files/ab/three.part"), "Half of a file that somebody is uploading.")
	write(t, filepath.Join(data, "exports/copy.zip"), "Only what is in files/ belongs to a backup.")
	var out bytes.Buffer
	if err := writeArchive(t.Context(), &out, testManifest(t), filepath.Join(data, "dump"), data); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// entry is one tar entry of a handmade archive.
type entry struct {
	name    string
	content string
	kind    byte
}

// handmade writes entries exactly as given, and then the manifest m with their hashes.
func handmade(t *testing.T, m Manifest, entries ...entry) []byte {
	t.Helper()
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	tw := tar.NewWriter(zw)
	add := func(e entry) {
		h := &tar.Header{Name: e.name, Typeflag: e.kind, Mode: 0o600}
		if e.kind == 0 {
			h.Typeflag = tar.TypeReg
		}
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(e.content))
		} else {
			h.Linkname = e.content
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := io.WriteString(tw, e.content); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, e := range entries {
		add(e)
		sum := sha256.Sum256([]byte(e.content))
		m.Entries = append(m.Entries, Entry{Name: e.name, Size: int64(len(e.content)), SHA256: hex.EncodeToString(sum[:])})
	}
	manifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	add(entry{name: manifestName, content: string(manifest)})
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func gunzip(t *testing.T, data []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func TestArchiveRoundTrip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	m, err := unpack(t.Context(), bytes.NewReader(goodArchive(t)), dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Files() != 2 || m.AppVersion != "0.1.0" {
		t.Errorf("manifest = %+v", m)
	}
	for name, want := range map[string]string{
		"database.dump": strings.Repeat("database ", 1000), "files/ab/one": "first file", "files/two": "",
	} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Errorf("%s = %.20q, %v", name, got, err)
		}
	}
}

func TestArchiveWithoutLocalFiles(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	write(t, filepath.Join(data, "dump"), "database")
	var out bytes.Buffer
	if err := writeArchive(t.Context(), &out, testManifest(t), filepath.Join(data, "dump"), data); err != nil {
		t.Fatal(err)
	}
	if m, err := unpack(t.Context(), &out, t.TempDir()); err != nil || m.Files() != 0 {
		t.Errorf("got %+v, %v", m, err)
	}
}

func TestBackupRefusesLinksInTheDataFolder(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	write(t, filepath.Join(data, "dump"), "database")
	write(t, filepath.Join(data, "secret"), "not a stored file")
	if err := os.MkdirAll(filepath.Join(data, "files"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../secret", filepath.Join(data, "files/link")); err != nil {
		t.Fatal(err)
	}
	if err := writeArchive(t.Context(), io.Discard, testManifest(t), filepath.Join(data, "dump"), data); err == nil {
		t.Error("the backup followed or skipped a link")
	}
}

// E05-REQ-04: whatever happened to the file, it is refused.
func TestDamagedArchives(t *testing.T) {
	t.Parallel()
	good := goodArchive(t)
	read := func(data []byte) error {
		_, err := readArchive(t.Context(), bytes.NewReader(data), func(string) (io.WriteCloser, error) { return discard{io.Discard}, nil })
		return err
	}
	refuse := func(name string, data []byte) {
		t.Helper()
		if err := read(data); err == nil || !strings.Contains(err.Error(), "damaged") {
			t.Errorf("%s: got %v", name, err)
		}
	}
	for n := range len(good) {
		refuse("truncated", good[:n])
	}
	// A few bits mean nothing, such as the time in the gzip header and padding between
	// compressed blocks. Without them, the content is still the same.
	content := gunzip(t, good)
	harmless := 0
	for i := range good {
		flipped := bytes.Clone(good)
		flipped[i] ^= 0x10
		if read(flipped) != nil {
			refuse("flipped bit", flipped)
		} else if harmless++; !bytes.Equal(gunzip(t, flipped), content) {
			t.Errorf("accepted changed content after flipping a bit in byte %d", i)
		}
	}
	if harmless > 20 {
		t.Errorf("%d of %d flipped bits were accepted", harmless, len(good))
	}
	refuse("text file", []byte("CREATE TABLE users ();"))
	refuse("data at the end", append(bytes.Clone(good), "more"...))
}

func TestHostileArchives(t *testing.T) {
	t.Parallel()
	dump := entry{name: dumpName, content: "database"}
	m := testManifest(t)
	for name, tc := range map[string]struct {
		entries []entry
		want    string
	}{
		"parent":            {[]entry{dump, {name: "files/../../escaped", content: "x"}}, "unexpected entry"},
		"parent only":       {[]entry{dump, {name: "../escaped", content: "x"}}, "unexpected entry"},
		"absolute":          {[]entry{dump, {name: "/tmp/escaped", content: "x"}}, "unexpected entry"},
		"empty element":     {[]entry{dump, {name: "files//x", content: "x"}}, "unexpected entry"},
		"unknown":           {[]entry{dump, {name: "previous.dump", content: "x"}}, "unexpected entry"},
		"the folder itself": {[]entry{dump, {name: "files", content: "x"}}, "unexpected entry"},
		"symbolic link":     {[]entry{dump, {name: "files/link", content: "/etc/passwd", kind: tar.TypeSymlink}}, "not a regular file"},
		"hard link":         {[]entry{dump, {name: "files/link", content: "/etc/passwd", kind: tar.TypeLink}}, "not a regular file"},
		"folder":            {[]entry{dump, {name: "files/dir/", kind: tar.TypeDir}}, "not a regular file"},
		"device":            {[]entry{dump, {name: "files/dev", kind: tar.TypeChar}}, "not a regular file"},
		"duplicate":         {[]entry{dump, {name: "files/a", content: "x"}, {name: "files/a", content: "x"}}, "twice"},
		"duplicate dump":    {[]entry{dump, dump}, "twice"},
		"file as folder":    {[]entry{dump, {name: "files/a", content: "x"}, {name: "files/a/b", content: "x"}}, "unpack"},
		"no database":       {[]entry{{name: "files/a", content: "x"}}, "no database"},
		"second manifest":   {[]entry{dump, {name: manifestName, content: `{"format":1,"app_version":"0.1.0","schema_version":1}`}}, "after the manifest"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parent := t.TempDir()
			dir := filepath.Join(parent, "a", "staging")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			_, err := unpack(t.Context(), bytes.NewReader(handmade(t, m, tc.entries...)), dir)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
			if escaped, _ := filepath.Glob(filepath.Join(parent, "*", "escaped")); len(escaped) > 0 {
				t.Errorf("wrote %v", escaped)
			}
			if escaped, _ := filepath.Glob(filepath.Join(parent, "escaped")); len(escaped) > 0 {
				t.Errorf("wrote %v", escaped)
			}
		})
	}
	if _, err := unpack(t.Context(), bytes.NewReader(handmade(t, m, dump, entry{name: "files/a", content: "x"})), t.TempDir()); err != nil {
		t.Errorf("the handmade archive itself is not valid: %v", err)
	}
}

func TestNewerBackupNamesTheVersionItNeeds(t *testing.T) {
	t.Parallel()
	dump := entry{name: dumpName, content: "database"}
	schema := testManifest(t)
	schema.AppVersion, schema.SchemaVersion = "7.8.9", schema.SchemaVersion+1
	m, err := unpack(t.Context(), bytes.NewReader(handmade(t, schema, dump)), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := checkVersion(m); err == nil || !strings.Contains(err.Error(), "7.8.9") {
		t.Errorf("newer schema: %v", err)
	}

	// A release can change only the job queue, which the schema version does not cover.
	app := testManifest(t)
	app.AppVersion = "7.8.9"
	if err := checkVersion(app); err == nil || !strings.Contains(err.Error(), "7.8.9") {
		t.Errorf("newer app: %v", err)
	}
	if err := checkVersion(testManifest(t)); err != nil {
		t.Errorf("same version: %v", err)
	}

	// A later layout may have entries that this build does not know.
	format := testManifest(t)
	format.AppVersion, format.Format = "7.8.9", archiveFormat+1
	_, err = unpack(t.Context(), bytes.NewReader(handmade(t, format, dump, entry{name: "search.index", content: "x"})), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "7.8.9") {
		t.Errorf("newer format: %v", err)
	}
}

func TestKeyFingerprint(t *testing.T) {
	t.Parallel()
	fingerprint := keyFingerprint(testKey)
	if fingerprint != keyFingerprint(testKey) || fingerprint == keyFingerprint(testKey+"x") {
		t.Error("the fingerprint does not identify the key")
	}
	if m := (Manifest{KeyFingerprint: fingerprint}); !m.MadeWith(testKey) || m.MadeWith(testKey+"x") {
		t.Error("the manifest does not recognize its key")
	}
	if strings.Contains(fingerprint, testKey) || strings.Contains(fingerprint, hex.EncodeToString([]byte(testKey))) {
		t.Error("the fingerprint contains the key")
	}
}
