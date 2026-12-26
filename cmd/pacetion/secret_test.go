package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// E10-REQ-15: the secret appears by itself, once.
func TestTheInternalSecretIsMadeOnce(t *testing.T) {
	t.Parallel()
	log := slog.New(slog.DiscardHandler)
	folder := t.TempDir()
	path := filepath.Join(folder, "secret")
	if err := makeInternalSecret(path, log); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(path)
	if err != nil || len(first) < 32 {
		t.Fatalf("got %d bytes, %v", len(first), err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v", info.Mode(), err)
	}
	if err := makeInternalSecret(path, log); err != nil {
		t.Fatal(err)
	}
	if again, err := os.ReadFile(path); err != nil || string(again) != string(first) {
		t.Errorf("another migrate changed the secret, %v", err)
	}
	if files, err := os.ReadDir(folder); err != nil || len(files) != 1 {
		t.Errorf("%d files are left, %v", len(files), err)
	}

	if err := makeInternalSecret(filepath.Join(folder, "none", "secret"), log); err != nil {
		t.Errorf("without the folder: %v", err)
	}
}
