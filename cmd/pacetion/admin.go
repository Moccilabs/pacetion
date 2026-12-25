package main

import (
	"context"
	"fmt"
	"io"

	"github.com/Moccilabs/pacetion/internal/platform/config"
)

// These commands are for whoever runs the installation. Being able to run them on the
// server is the permission.

// openApp connects to the database without serving or running jobs. The log goes to
// stderr, so that stdout holds nothing but the result.
func openApp(ctx context.Context, stderr io.Writer) (*app, error) {
	cfg, err := config.LoadApp()
	if err != nil {
		return nil, err
	}
	return newApp(ctx, cfg, newLogger(stderr, cfg.LogLevel), false)
}

func resetPassword(ctx context.Context, email string, stdout, stderr io.Writer) error {
	a, err := openApp(ctx, stderr)
	if err != nil {
		return err
	}
	defer a.close()
	link, err := a.identity.IssueResetLink(ctx, email)
	if err != nil {
		return err
	}
	fmt.Fprintln(stderr, "Pass this link on to the user. It works once, for 1 hour, and replaces earlier ones.")
	fmt.Fprintln(stdout, link)
	return nil
}

func restoreWorkspace(ctx context.Context, slug string, stdout, stderr io.Writer) error {
	a, err := openApp(ctx, stderr)
	if err != nil {
		return err
	}
	defer a.close()
	name, err := a.workspaces.Restore(ctx, slug)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s is back at %s\n", name, a.cfg.BaseURL.JoinPath(slug))
	return nil
}
