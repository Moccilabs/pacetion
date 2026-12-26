package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
)

// makeInternalSecret writes a random secret for the app and the collab service into a file that
// both can read, unless there is one already. An installation that sets PACETION_INTERNAL_SECRET
// has no such file, and neither has one without the folder: it runs no collab service.
func makeInternalSecret(path string, log *slog.Logger) error {
	folder, err := os.Stat(filepath.Dir(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("the folder of the internal secret: %w", err)
	}
	if content, err := os.ReadFile(path); err == nil && len(content) > 0 || err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// Whoever reads the file sees the whole secret or none, also when this stops half way.
	file, err := os.CreateTemp(filepath.Dir(path), ".secret-") // only its owner can read it
	if err != nil {
		return fmt.Errorf("make the internal secret: %w", err)
	}
	defer func() { _ = os.Remove(file.Name()) }()
	_, err = file.WriteString(rand.Text() + rand.Text() + "\n")
	if owner, ok := folder.Sys().(*syscall.Stat_t); ok && os.Geteuid() == 0 {
		// This runs as root in compose.yaml, and the services do not.
		err = errors.Join(err, file.Chown(int(owner.Uid), int(owner.Gid)))
	}
	if err = errors.Join(err, file.Sync(), file.Close()); err == nil {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		return fmt.Errorf("make the internal secret: %w", err)
	}
	log.Info("made the internal secret, because PACETION_INTERNAL_SECRET is not set")
	return nil
}
