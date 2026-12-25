package backup

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/Moccilabs/pacetion/internal/platform/db"
	"github.com/Moccilabs/pacetion/internal/platform/version"
)

// archiveFormat is the version of the archive layout. A reader refuses higher numbers.
const archiveFormat = 1

// Names in the archive. The manifest comes last, because it holds the hashes of the others.
const (
	manifestName = "manifest.json"
	dumpName     = "database.dump"
	filesDir     = "files"
)

// maxManifestBytes keeps a hostile archive from filling the memory. One entry takes about 150 bytes.
const maxManifestBytes = 512 << 20

// Manifest describes a backup.
type Manifest struct {
	Format int `json:"format"`
	// AppVersion is the oldest Pacetion that surely understands the backup: the one that
	// made it or, before an upgrade, the minimum of the schema that the old version used.
	AppVersion     string    `json:"app_version"`
	SchemaVersion  int64     `json:"schema_version"`
	CreatedAt      time.Time `json:"created_at"`
	KeyFingerprint string    `json:"key_fingerprint"`
	// DatabaseOnly says that the local files are not included, because an upgrade does not
	// touch them. Such a backup only fits the database that DatabaseID names.
	DatabaseOnly bool   `json:"database_only,omitempty"`
	DatabaseID   string `json:"database_id,omitempty"`
	// S3Files is the number of files that people have uploaded to S3. They are not included.
	S3Files int64   `json:"s3_files,omitempty"`
	Entries []Entry `json:"entries"`
}

// Entry is one file in the archive.
type Entry struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Files returns the number of local files in the backup.
func (m Manifest) Files() int { return max(len(m.Entries)-1, 0) }

// MadeWith tells whether secretKey was the PACETION_SECRET_KEY at the time of the backup.
func (m Manifest) MadeWith(secretKey string) bool {
	return hmac.Equal([]byte(m.KeyFingerprint), []byte(keyFingerprint(secretKey)))
}

// keyFingerprint tells two values of PACETION_SECRET_KEY apart without revealing them.
func keyFingerprint(secretKey string) string {
	mac := hmac.New(sha256.New, []byte(secretKey))
	mac.Write([]byte("pacetion backup key fingerprint"))
	return hex.EncodeToString(mac.Sum(nil))
}

// writeArchive packs the dump and, unless m.DatabaseOnly is set, everything in
// dataDir/files. It fills in m.Entries.
func writeArchive(ctx context.Context, w io.Writer, m Manifest, dumpPath, dataDir string) error {
	zw, err := gzip.NewWriterLevel(w, gzip.BestSpeed) // the dump is already compressed
	if err != nil {
		return err
	}
	tw := tar.NewWriter(zw)
	add := func(name string, f fs.File) error {
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		if err := tw.WriteHeader(header(name, info.Size(), m.CreatedAt)); err != nil {
			return err
		}
		hash := sha256.New()
		if _, err := io.CopyN(io.MultiWriter(tw, hash), contextReader{ctx, f}, info.Size()); err != nil {
			return fmt.Errorf("pack %s: %w", name, err)
		}
		m.Entries = append(m.Entries, Entry{Name: name, Size: info.Size(), SHA256: hex.EncodeToString(hash.Sum(nil))})
		return nil
	}

	dump, err := os.Open(dumpPath)
	if err != nil {
		return err
	}
	if err := add(dumpName, dump); err != nil {
		return err
	}
	if !m.DatabaseOnly {
		if err := eachFile(dataDir, add); err != nil {
			return err
		}
	}

	manifest, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(header(manifestName, int64(len(manifest)), m.CreatedAt)); err != nil {
		return err
	}
	if _, err := tw.Write(manifest); err != nil {
		return err
	}
	return errors.Join(tw.Close(), zw.Close())
}

// unfinished ends the names of files that are still being uploaded.
const unfinished = ".part"

// eachFile calls add for every local file.
func eachFile(dataDir string, add func(name string, f fs.File) error) error {
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	return fs.WalkDir(root.FS(), filesDir, func(name string, d fs.DirEntry, err error) error {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil // no files yet, or deleted since the dump
		case err != nil:
			return err
		case d.IsDir() || d.Type().IsRegular() && strings.HasSuffix(name, unfinished):
			return nil
		case !d.Type().IsRegular() || !validName(name):
			return fmt.Errorf("%q in the data folder is not a file that Pacetion stored", name)
		}
		f, err := root.Open(name)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		return add(name, f)
	})
}

func header(name string, size int64, at time.Time) *tar.Header {
	return &tar.Header{Typeflag: tar.TypeReg, Name: name, Size: size, Mode: 0o600, ModTime: at}
}

func damaged(format string, args ...any) error {
	return fmt.Errorf("the file is damaged or is not a Pacetion backup: %w", fmt.Errorf(format, args...))
}

// validName accepts the entries that a backup may contain. Paths that leave the folder,
// absolute paths and empty path elements are not valid.
func validName(name string) bool {
	return name == manifestName || name == dumpName || fs.ValidPath(name) && strings.HasPrefix(name, filesDir+"/")
}

// readArchive reads the whole archive and checks it against its manifest. create receives
// every entry but the manifest; what it writes can only be trusted when readArchive succeeds.
func readArchive(ctx context.Context, r io.Reader, create func(name string) (io.WriteCloser, error)) (Manifest, error) {
	zr, err := gzip.NewReader(bufio.NewReader(contextReader{ctx, r}))
	if err != nil {
		return Manifest{}, damaged("%w", err)
	}
	var (
		m      *Manifest
		found  = map[string]Entry{}
		refuse error // Only returned at the end: a newer format deserves its own message.
		tr     = tar.NewReader(zr)
	)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil && !errors.Is(err, tar.ErrInsecurePath) {
			return Manifest{}, damaged("%w", err)
		}
		if refuse == nil {
			refuse = checkHeader(h, found, m != nil)
		}
		switch {
		case h.Name == manifestName && h.Typeflag == tar.TypeReg && m == nil:
			if m, err = readManifest(tr); err != nil {
				return Manifest{}, err
			}
		case refuse == nil:
			if found[h.Name], err = readEntry(tr, h.Name, create); err != nil {
				return Manifest{}, err
			}
		}
	}
	// The checksum of the compressed data comes after the last entry.
	if _, err := io.Copy(io.Discard, zr); err != nil {
		return Manifest{}, damaged("%w", err)
	}
	switch {
	case m == nil:
		return Manifest{}, damaged("it has no manifest")
	case m.Format > archiveFormat:
		return Manifest{}, checkVersion(*m)
	case refuse != nil:
		return Manifest{}, refuse
	}
	return *m, m.check(found)
}

func checkHeader(h *tar.Header, found map[string]Entry, complete bool) error {
	switch _, duplicate := found[h.Name]; {
	case h.Typeflag != tar.TypeReg:
		return damaged("entry %q is not a regular file", h.Name)
	case !validName(h.Name):
		return damaged("unexpected entry %q", h.Name)
	case duplicate:
		return damaged("entry %q exists twice", h.Name)
	case complete:
		return damaged("entry %q comes after the manifest", h.Name)
	}
	return nil
}

func readManifest(r io.Reader) (*Manifest, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxManifestBytes+1))
	if err != nil {
		return nil, damaged("%w", err)
	}
	if len(data) > maxManifestBytes {
		return nil, damaged("the manifest is too large")
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, damaged("read the manifest: %w", err)
	}
	if m.Format < 1 || m.SchemaVersion < 1 || !semver.IsValid("v"+m.AppVersion) {
		return nil, damaged("the manifest is incomplete")
	}
	return &m, nil
}

func readEntry(r io.Reader, name string, create func(string) (io.WriteCloser, error)) (Entry, error) {
	w, err := create(name)
	if err != nil {
		return Entry{}, fmt.Errorf("unpack %q: %w", name, err)
	}
	hash := sha256.New()
	in := &errorReader{r: r}
	size, err := io.Copy(io.MultiWriter(w, hash), in)
	closeErr := w.Close()
	if in.err != nil {
		return Entry{}, damaged("read %q: %w", name, in.err)
	}
	if err := errors.Join(err, closeErr); err != nil {
		return Entry{}, fmt.Errorf("unpack %q: %w", name, err)
	}
	return Entry{Name: name, Size: size, SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}

// check compares the manifest with the entries that were in the archive.
func (m Manifest) check(found map[string]Entry) error {
	if !slices.ContainsFunc(m.Entries, func(e Entry) bool { return e.Name == dumpName }) {
		return damaged("it has no database")
	}
	listed := map[string]bool{}
	for _, want := range m.Entries {
		got, ok := found[want.Name]
		switch {
		case listed[want.Name]:
			return damaged("the manifest lists %q twice", want.Name)
		case !ok:
			return damaged("%q is missing", want.Name)
		case got != want:
			return damaged("%q does not match its checksum", want.Name)
		}
		listed[want.Name] = true
	}
	for name := range found {
		if !listed[name] {
			return damaged("%q is not in the manifest", name)
		}
	}
	return nil
}

// checkVersion refuses backups that this build does not understand.
func checkVersion(m Manifest) error {
	latest, err := db.LatestSchema()
	if err != nil {
		return err
	}
	// A newer release may have changed only the tables of the job queue, which have their own version.
	newerApp := semver.Compare("v"+m.AppVersion, "v"+version.Version) > 0
	if newerApp || m.Format > archiveFormat || m.SchemaVersion > latest {
		return fmt.Errorf("the backup is newer than this Pacetion: it needs Pacetion %s or newer (schema %d), but this is %s (schema %d)",
			m.AppVersion, m.SchemaVersion, version.Version, latest)
	}
	return nil
}

// contextReader stops a long copy when ctx ends.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// errorReader remembers a read error, to tell it apart from a write error after io.Copy.
type errorReader struct {
	r   io.Reader
	err error
}

func (e *errorReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		e.err = err
	}
	return n, err
}
