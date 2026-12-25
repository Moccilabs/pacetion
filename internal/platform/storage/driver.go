package storage

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
)

// Where the content of a file can be. The names are in the database.
const (
	onDisk = "disk"
	inS3   = "s3"
)

// batchSize is how many names each passes on at once.
const batchSize = 1000

// ErrUnavailable says that the storage does not answer. Trying again later can help.
var ErrUnavailable = errors.New("the file storage does not answer")

// driver keeps contents. Names are relative paths with slashes.
type driver interface {
	// put stores everything that r has. After an error there is no content with that name.
	put(ctx context.Context, name string, r io.Reader) (size int64, err error)
	// open returns a content. The error is fs.ErrNotExist when there is none.
	open(ctx context.Context, name string) (io.ReadSeekCloser, error)
	// remove deletes a content, and what is left of one that was never finished. It is fine
	// when there is neither.
	remove(ctx context.Context, name string) error
	// removeFolder deletes a folder if nothing is in it.
	removeFolder(folder string) error
	// folders returns the names of the folders in a folder.
	folders(ctx context.Context, parent string) ([]string, error)
	// each calls fn with the names of the contents in a folder, also of those that were never
	// finished, some at a time. fn may delete them.
	each(ctx context.Context, folder string, fn func(names []string) error) error
}

// diskDriver keeps contents on a Disk.
type diskDriver struct{ *Disk }

func (d diskDriver) put(ctx context.Context, name string, r io.Reader) (int64, error) {
	return d.Create(ctx, name, func(w io.Writer) error {
		_, err := io.Copy(w, r)
		return err
	})
}

func (d diskDriver) open(_ context.Context, name string) (io.ReadSeekCloser, error) {
	return d.Open(name)
}

func (d diskDriver) remove(_ context.Context, name string) error {
	return errors.Join(d.Delete(name), d.Delete(name+unfinished))
}

func (d diskDriver) removeFolder(folder string) error {
	dir, err := d.path(folder)
	if err != nil {
		return err
	}
	if err := os.Remove(dir); !errors.Is(err, fs.ErrExist) { // that is: it is not empty
		return ignoreMissing(err)
	}
	return nil
}

func (d diskDriver) folders(_ context.Context, parent string) (names []string, err error) {
	dir, err := d.path(parent)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err := ignoreMissing(err); err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

func (d diskDriver) each(ctx context.Context, folder string, fn func(names []string) error) error {
	dir, err := d.path(folder)
	if err != nil {
		return err
	}
	f, err := os.Open(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// All names first: deleting while reading could skip some.
	entries, err := f.ReadDir(-1)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() {
			names = append(names, path.Join(folder, strings.TrimSuffix(e.Name(), unfinished)))
		}
	}
	for len(names) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := min(len(names), batchSize)
		if err := fn(names[:n]); err != nil {
			return err
		}
		names = names[n:]
	}
	return nil
}
