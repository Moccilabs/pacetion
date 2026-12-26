package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Moccilabs/pacetion/internal/platform/backup"
	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
	"github.com/Moccilabs/pacetion/internal/platform/version"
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
		{"restore -replace a.tar.gz", ""},
		{"restore a.tar.gz -replace -accept-other-key", ""},
		{"migrate", ""},
		{"migrate -restore-point", ""},
		{"migrate -trial-copy", ""},
		{"migrate now", "unexpected argument"},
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

// E05-REQ-10: an app that is too old for the schema does not start.
func TestOldAppRefusesNewSchema(t *testing.T) {
	d := dbtest.New(t)
	if _, err := dbtest.Pool(t, d.OwnerURL()).Exec(t.Context(), "UPDATE schema_info SET min_app_version = '99.1.2'"); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"PACETION_BASE_URL": "http://localhost:8080", "PACETION_DATABASE_URL": d.AppURL(), "PACETION_LISTEN_ADDR": "127.0.0.1:0",
		"PACETION_SECRET_KEY": secretKey, "PACETION_INTERNAL_SECRET": secretKey,
	} {
		t.Setenv(name, value)
	}
	for _, command := range []string{"serve", "worker"} {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		var stdout, stderr bytes.Buffer
		err := run(ctx, []string{command}, &stdout, &stderr)
		cancel()
		if err == nil {
			t.Fatalf("%s started", command)
		}
		for _, want := range []string{version.Version, "99.1.2", "start that version", "restore -replace"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: the error does not mention %q: %v", command, want, err)
			}
		}
	}
}

func TestRestoreMessages(t *testing.T) {
	t.Parallel()
	if text := restoreSummary(backup.Manifest{KeyFingerprint: "of another key"}, "key"); !strings.Contains(text, backup.WithoutKey) {
		t.Errorf("the summary does not say what stops working: %s", text)
	}
	if text := restoreSummary(backup.Manifest{DatabaseOnly: true}, "key"); !strings.Contains(text, "local files stayed") {
		t.Errorf("the summary does not mention the local files: %s", text)
	}
	for count, mentioned := range map[int64]bool{0: false, 2: true} {
		m := backup.Manifest{S3Files: count}
		if text := restoreSummary(m, "key"); strings.Contains(text, "2 files are in S3") != mentioned {
			t.Errorf("the summary with %d files in S3: %s", count, text)
		}
		if text := m.S3Reminder(); strings.Contains(text, "the 2 files that are in S3") != mentioned || (text != "") != mentioned {
			t.Errorf("the reminder with %d files in S3: %s", count, text)
		}
	}
	const suffix = "Nothing was restored"
	if err := explainFailure(errors.New("damaged")); !strings.Contains(err.Error(), suffix) {
		t.Errorf("got %v", err)
	}
	if err := explainFailure(fmt.Errorf("migrate: %w", backup.ErrNotUndone)); strings.Contains(err.Error(), suffix) {
		t.Errorf("got %v", err)
	}
}
