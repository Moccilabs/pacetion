package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/readmodel"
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

// chosenWeek returns the Monday of the week that a day belongs to, or of the last week that is
// over.
func chosenWeek(day string, now time.Time) (time.Time, error) {
	chosen := now.UTC().AddDate(0, 0, -7)
	if day != "" {
		var err error
		if chosen, err = time.Parse(time.DateOnly, day); err != nil {
			return time.Time{}, errors.New("-week needs a day such as 2026-12-14")
		}
	}
	since := (int(chosen.Weekday()) + 6) % 7 // days since Monday
	monday := time.Date(chosen.Year(), chosen.Month(), chosen.Day()-since, 0, 0, 0, 0, time.UTC)
	if monday.AddDate(0, 0, 7).After(now) {
		return time.Time{}, fmt.Errorf("the week of %s is not over yet", monday.Format(time.DateOnly))
	}
	return monday, nil
}

func activeMembers(ctx context.Context, monday time.Time, stdout, stderr io.Writer) error {
	a, err := openApp(ctx, stderr)
	if err != nil {
		return err
	}
	defer a.close()
	workspaces, total, err := a.readmodel.ActiveMembers(ctx, monday)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Active members from %s to %s (UTC)\n\n", monday.Format(time.DateOnly), monday.AddDate(0, 0, 6).Format(time.DateOnly))
	table := tabwriter.NewWriter(stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "WORKSPACE\tACTIVE\tMEMBERS\tSHARE")
	for _, w := range workspaces {
		fmt.Fprintf(table, "%s (%s)\t%d\t%d\t%s\n", w.Name, w.Slug, w.Active, w.Members, share(w))
	}
	fmt.Fprintf(table, "Total\t%d\t%d\t%s\n", total.Active, total.Members, share(total))
	if err := table.Flush(); err != nil {
		return err
	}
	_, err = fmt.Fprint(stdout, `
Members are the Owners, Admins and Members at the end of the week. Guests are left out.
Active are those who created or changed a work item, its description or a comment.
In the total everyone counts once, also people in several workspaces.
`)
	return err
}

func share(use readmodel.Use) string {
	if use.Members == 0 {
		return "no members"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(use.Active)/float64(use.Members))
}
