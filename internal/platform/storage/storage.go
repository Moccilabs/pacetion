// Package storage keeps files (AD-11).
//
// A Store has the files that people upload. It writes their contents to the disk of the server or
// to S3, and knows in the database what they are. Every file has an owner, such as a work item.
// The module of the owner decides who may read it: nothing here asks for a permission.
//
// Files that the server makes for itself, such as exports, are on a Disk without a Store.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
)

// unfinished ends the name of a file that is still being written.
const unfinished = ".part"

// Disk keeps files in a folder. Names are relative paths with slashes. Only the folder
// "files" is in a backup.
type Disk struct{ dir string }

// NewDisk returns the files in dir. The folder only has to exist when something is stored.
func NewDisk(dir string) *Disk { return &Disk{dir: dir} }

func (d *Disk) path(name string) (string, error) {
	if !fs.ValidPath(name) || name == "." {
		return "", fmt.Errorf("storage: %q is not the name of a file", name)
	}
	return filepath.Join(d.dir, filepath.FromSlash(name)), nil
}

// Create stores what write writes. The file has its name only once it is complete and on
// disk: after an error or a crash there is none with that name.
func (d *Disk) Create(ctx context.Context, name string, write func(w io.Writer) error) (size int64, err error) {
	target, err := d.path(name)
	if err != nil {
		return 0, err
	}
	if err := makeDir(filepath.Dir(target)); err != nil {
		return 0, err
	}
	f, err := os.OpenFile(target+unfinished, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, ignoreMissing(os.Remove(target+unfinished)))
		}
	}()
	counted := &counter{ctx: ctx, w: f}
	err = write(counted)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return 0, err
	}
	if err := os.Rename(target+unfinished, target); err != nil {
		return 0, err
	}
	if err := syncDir(filepath.Dir(target)); err != nil {
		return 0, errors.Join(err, os.Remove(target))
	}
	return counted.n, nil
}

// TemporaryFile is a file without a name.
type TemporaryFile interface {
	io.ReadWriteSeeker
	io.Closer
}

// Temporary returns an empty file that is gone when it is closed or the process ends. Only a
// crash at the very moment of its creation leaves it in the folder, where List finds it.
func (d *Disk) Temporary(folder string) (TemporaryFile, error) {
	dir, err := d.path(folder)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, "temporary-*")
	if err != nil {
		return nil, err
	}
	if err := ignoreMissing(os.Remove(f.Name())); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

// Open returns a stored file. The error is fs.ErrNotExist when there is none.
func (d *Disk) Open(name string) (io.ReadSeekCloser, error) {
	target, err := d.path(name)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(target)
	if err != nil {
		return nil, err // not a nil *os.File in an interface
	}
	return f, nil
}

// Delete removes a file. It is fine when there is none.
func (d *Disk) Delete(name string) error {
	target, err := d.path(name)
	if err != nil {
		return err
	}
	return ignoreMissing(os.Remove(target))
}

// List returns the names of all files in a folder whose name, without the folder, starts with
// prefix. Those that were never finished, because the process was killed, are in it too.
func (d *Disk) List(folder, prefix string) (names []string, err error) {
	dir, err := d.path(folder)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err := ignoreMissing(err); err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), prefix) {
			names = append(names, path.Join(folder, e.Name()))
		}
	}
	return names, nil
}

// IsFull reports whether an error means that there is no space left for a file.
func IsFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) || errors.Is(err, errFull)
}

func ignoreMissing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// makeDir creates a folder that survives a power failure together with the files in it.
func makeDir(dir string) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	parent := filepath.Dir(dir)
	if parent == dir {
		return nil
	}
	if err := makeDir(parent); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return syncDir(parent)
}

// syncDir makes a new name survive a power failure, if the file system can do that.
func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = f.Sync()
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, errors.ErrUnsupported) {
		err = nil // some network file systems
	}
	return errors.Join(err, f.Close())
}

// counter counts what is written, and stops when ctx ends.
type counter struct {
	ctx context.Context
	w   io.Writer
	n   int64
}

func (c *counter) Write(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}
