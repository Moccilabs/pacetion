package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/Moccilabs/pacetion/internal/platform/backup"
	"github.com/Moccilabs/pacetion/internal/platform/config"
)

type backupOptions struct {
	every time.Duration // 0 makes one backup
	keep  int
}

func (o backupOptions) check(flags *flag.FlagSet) error {
	given := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { given[f.Name] = true })
	switch {
	case given["keep"] && !given["every"]:
		return errors.New("-keep only works together with -every: a single backup deletes nothing")
	case given["every"] && o.every < time.Minute:
		return errors.New("-every must be at least 1m")
	case o.keep < 1:
		return errors.New("-keep must be at least 1")
	}
	return nil
}

func runBackup(ctx context.Context, opts backupOptions, stdout io.Writer) error {
	cfg, err := config.LoadBackup()
	if err != nil {
		return err
	}
	source := backup.Source{
		OwnerDatabaseURL: cfg.OwnerDatabaseURL, SecretKey: cfg.SecretKey, DataDir: cfg.DataDir, BackupDir: cfg.BackupDir,
	}
	if opts.every > 0 {
		return backup.Schedule(ctx, source, opts.every, opts.keep, newLogger(stdout, cfg.LogLevel))
	}
	res, err := backup.Create(ctx, source)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Backup written and verified: %s (%d bytes, Pacetion %s, schema %d, %d files)\n%s\n",
		res.Path, res.Size, res.Manifest.AppVersion, res.Manifest.SchemaVersion, res.Manifest.Files(), backup.KeyReminder)
	if reminder := res.Manifest.S3Reminder(); reminder != "" {
		fmt.Fprintln(stdout, reminder)
	}
	return nil
}

type migrateOptions struct {
	restorePoint bool
	trialCopy    bool
}

func runMigrate(ctx context.Context, opts migrateOptions, stdout io.Writer) error {
	cfg, err := config.LoadMigrate()
	if err != nil {
		return err
	}
	log := newLogger(stdout, cfg.LogLevel)
	if err := backup.Upgrade(ctx, backup.Installation{
		OwnerDatabaseURL: cfg.OwnerDatabaseURL, DatabaseURL: cfg.DatabaseURL, SecretKey: cfg.SecretKey, BackupDir: cfg.BackupDir, Log: log,
		RestorePoint: opts.restorePoint, TrialCopy: opts.trialCopy,
	}); err != nil || cfg.SecretFile == "" {
		return err
	}
	return makeInternalSecret(cfg.SecretFile, log)
}

type restoreOptions struct {
	file           string
	acceptOtherKey bool
	replace        bool
}

func runRestore(ctx context.Context, opts restoreOptions, stdout, stderr io.Writer) error {
	cfg, err := config.LoadRestore()
	if err != nil {
		return err
	}
	m, err := backup.Restore(ctx, opts.file, backup.Target{
		OwnerDatabaseURL: cfg.OwnerDatabaseURL, DatabaseURL: cfg.DatabaseURL, SecretKey: cfg.SecretKey, DataDir: cfg.DataDir,
		AcceptOtherKey: opts.acceptOtherKey, Replace: opts.replace, Log: newLogger(stderr, cfg.LogLevel),
	})
	if errors.Is(err, backup.ErrOtherKey) {
		return fmt.Errorf("%w. Set the old key, or continue without it by adding -accept-other-key. In that case, %s. Nothing was changed", err, backup.WithoutKey)
	}
	if err != nil {
		return explainFailure(err)
	}
	fmt.Fprint(stdout, restoreSummary(m, cfg.SecretKey))
	return nil
}

func explainFailure(err error) error {
	if errors.Is(err, backup.ErrNotUndone) {
		return err
	}
	return fmt.Errorf("%w. Nothing was restored", err)
}

func restoreSummary(m backup.Manifest, secretKey string) string {
	content := fmt.Sprintf("Pacetion %s, schema %d, %d files", m.AppVersion, m.SchemaVersion, m.Files())
	if m.DatabaseOnly {
		content = fmt.Sprintf("schema %d, only the database: the local files stayed", m.SchemaVersion)
	}
	text := fmt.Sprintf("Restored the backup from %s (%s). You can start Pacetion now.\n", m.CreatedAt.Format(time.RFC3339), content)
	if m.S3Files > 0 {
		text += fmt.Sprintf("%d files are in S3 and were not in the backup. Start Pacetion with the same PACETION_S3_ variables, and restore the bucket if it has lost them.\n", m.S3Files)
	}
	if !m.MadeWith(secretKey) {
		text += "PACETION_SECRET_KEY is not the key from the time of the backup: " + backup.WithoutKey + ".\n"
	}
	return text
}
