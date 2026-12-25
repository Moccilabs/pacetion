package main

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Moccilabs/pacetion/internal/platform/backup"
)

func TestBackupAndRestoreArguments(t *testing.T) {
	// Without configuration a valid command line stops at the first missing variable.
	for _, name := range []string{"PACETION_OWNER_DATABASE_URL", "PACETION_DATABASE_URL", "PACETION_SECRET_KEY"} {
		t.Setenv(name, "")
	}
	for _, tc := range []struct {
		args  string
		usage string // the usage error, or "" for a valid command line
	}{
		{"backup", ""},
		{"backup -every 24h -keep 7", ""},
		{"backup --every 24h", ""},
		{"backup -keep 3", "-keep only works"},
		{"backup -every 1s", "at least 1m"},
		{"backup -every 0s", "at least 1m"},
		{"backup -every 24h -keep 0", "at least 1"},
		{"backup file", "unexpected argument"},
		{"restore", "needs the backup file"},
		{"restore a.tar.gz", ""},
		{"restore --accept-other-key a.tar.gz", ""},
		{"restore a.tar.gz --accept-other-key", ""},
		{"restore a.tar.gz b.tar.gz", "unexpected argument"},
	} {
		var stdout, stderr bytes.Buffer
		err := run(t.Context(), strings.Fields(tc.args), &stdout, &stderr)
		if tc.usage == "" {
			if errors.Is(err, errUsage) || err == nil || !strings.Contains(err.Error(), "PACETION_OWNER_DATABASE_URL") {
				t.Errorf("%s: got %v, want an error about the configuration", tc.args, err)
			}
		} else if !errors.Is(err, errUsage) || !strings.Contains(stderr.String(), tc.usage) {
			t.Errorf("%s: got %v and %q, want %q", tc.args, err, stderr.String(), tc.usage)
		}
	}
}

func TestRestoreMessages(t *testing.T) {
	t.Parallel()
	if text := restoreSummary(backup.Manifest{KeyFingerprint: "of another key"}, "key"); !strings.Contains(text, backup.WithoutKey) {
		t.Errorf("the summary does not say what stops working: %s", text)
	}
	const suffix = "Nothing was restored"
	if err := explainFailure(errors.New("damaged")); !strings.Contains(err.Error(), suffix) {
		t.Errorf("got %v", err)
	}
	if err := explainFailure(fmt.Errorf("migrate: %w", backup.ErrNotUndone)); strings.Contains(err.Error(), suffix) {
		t.Errorf("got %v", err)
	}
}
