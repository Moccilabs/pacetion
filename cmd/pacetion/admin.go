package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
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
	if a.cloud != nil {
		return errors.New("there are no passwords in the cloud: people reset theirs at Clerk")
	}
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

// errFilesMissing has an exit code of its own, so that a script can tell it from a check that failed.
var errFilesMissing = errors.New("files are missing")

// missingFiles names no file as people called it: whoever runs the server has no reason to read that.
func missingFiles(ctx context.Context, stdout, stderr io.Writer) error {
	a, err := openApp(ctx, stderr)
	if err != nil {
		return err
	}
	defer a.close()
	missing := 0
	table := tabwriter.NewWriter(stdout, 0, 0, 3, ' ', 0)
	total, err := a.files.Missing(ctx, func(f storage.File) {
		if missing++; missing == 1 {
			fmt.Fprintln(table, "FILE\tWORKSPACE\tBELONGS TO\tBYTES\tUPLOADED")
		}
		owner := f.WorkspaceID.String()
		if f.WorkspaceID == uuid.Nil {
			owner = "none"
		}
		fmt.Fprintf(table, "%s\t%s\t%s %s\t%d\t%s\n", f.ID, owner, f.OwnerType, f.OwnerID, f.Size, f.CreatedAt.UTC().Format(time.RFC3339))
	})
	if err := errors.Join(table.Flush(), err); err != nil {
		return err
	}
	if missing > 0 {
		return fmt.Errorf("%d of %d %w", missing, total, errFilesMissing)
	}
	fmt.Fprintf(stdout, "All %d files are there\n", total)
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
	return percent(use.Active, use.Members)
}

func percent(part, whole int) string { return fmt.Sprintf("%.1f%%", 100*float64(part)/float64(whole)) }

func unreadNotifications(ctx context.Context, stdout, stderr io.Writer) error {
	a, err := openApp(ctx, stderr)
	if err != nil {
		return err
	}
	defer a.close()
	workspaces, total, err := a.readmodel.UnreadNotifications(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Notifications that were still unread after 7 days\n\n")
	table := tabwriter.NewWriter(stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "WORKSPACE\tUNREAD\tNOTIFICATIONS\tSHARE")
	row := func(name string, u readmodel.Unread) {
		share := "none yet"
		if u.Total > 0 {
			share = percent(u.Unread, u.Total)
		}
		fmt.Fprintf(table, "%s\t%d\t%d\t%s\n", name, u.Unread, u.Total, share)
	}
	for _, w := range workspaces {
		row(fmt.Sprintf("%s (%s)", w.Name, w.Slug), w)
	}
	row("Total", total)
	if err := table.Flush(); err != nil {
		return err
	}
	_, err = fmt.Fprint(stdout, `
These are the notifications of present members that came between 180 and 7 days ago.
One that was read later than after 7 days counts as unread, too. Those of archived projects and
of projects that the member may not see any more are left out, because nobody can open them.
`)
	return err
}
