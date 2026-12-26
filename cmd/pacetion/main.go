// Command pacetion runs Pacetion: one binary with the API, web app, worker and migrations.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/version"
	"github.com/Moccilabs/pacetion/internal/workspace"
)

const usage = `Usage: pacetion <command>

Commands:
  serve [-worker=false]     serve the web app and API, and run background jobs
  worker                    run background jobs only
  migrate [-restore-point | -trial-copy]
                            prepare the database, then exit. Before an upgrade it makes a
                            backup, and it puts the database back if the upgrade fails.
                            Both options are for the cloud, see docs/cloud.md: with the first
                            it only marks the moment in the archive of PostgreSQL, and with
                            the second a restored copy has no way back
  backup [-every 24h] [-keep 7]
                            write one backup, or one per interval and keep the newest
  restore [-replace] [-accept-other-key] <file>
                            put a backup into an empty installation, or replace this one
  reset-password <email>    print a link with which this user can choose a new password
  restore-workspace <slug>  bring back a workspace that was deleted in the last 90 days
  missing-files             list the uploaded files whose content is gone, after a restore
  active-members [-week YYYY-MM-DD]
                            count who worked in a week, from Monday in UTC. The default is
                            the last full week; any day of another one chooses that
  unread-notifications      count the notifications that were still unread after 7 days
  openapi [-paid]           print the API description, or only the part for paid features
  version                   print the version, then exit
`

func main() {
	// The first signal starts a graceful shutdown, the second one kills the process.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop)
	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	switch {
	case errors.Is(err, errUsage):
		os.Exit(2)
	case errors.Is(err, errFilesMissing):
		fmt.Fprintln(os.Stderr, "pacetion:", err)
		os.Exit(3)
	case err != nil:
		fmt.Fprintln(os.Stderr, "pacetion:", err)
		os.Exit(1)
	}
}

var errUsage = errors.New("usage")

// commandArguments lists the commands that take an argument, and what it is.
var commandArguments = map[string]string{
	"reset-password":    "the email address of an account",
	"restore-workspace": "the slug of a workspace, which is its part of the URL",
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage, paidUsage)
		return errUsage
	}
	if command, ok := paidCommands[args[0]]; ok {
		return command(ctx, args[1:], stdout, stderr)
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	usage := usage + paidUsage
	flags.Usage = func() { fmt.Fprint(stderr, usage) }
	withWorker := true
	var backupOpts backupOptions
	var restoreOpts restoreOptions
	onlyPaid := false
	var week string
	var migrate migrateOptions
	switch args[0] {
	case "serve":
		flags.BoolVar(&withWorker, "worker", true, "also run background jobs")
	case "backup":
		flags.DurationVar(&backupOpts.every, "every", 0, "repeat after this time")
		flags.IntVar(&backupOpts.keep, "keep", 7, "number of repeated backups to keep")
	case "migrate":
		flags.BoolVar(&migrate.restorePoint, "restore-point", false, "mark the moment in the archive instead of making a backup")
		flags.BoolVar(&migrate.trialCopy, "trial-copy", false, "make no backup, because this database is only a restored copy to try out")
	case "active-members":
		flags.StringVar(&week, "week", "", "a day of the week to look at")
	case "restore":
		flags.BoolVar(&restoreOpts.acceptOtherKey, "accept-other-key", false, "continue with another PACETION_SECRET_KEY")
		flags.BoolVar(&restoreOpts.replace, "replace", false, "give up what is in the installation now")
	case "openapi":
		flags.BoolVar(&onlyPaid, "paid", false, "only the operations from ee/")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return errUsage
	}
	if args[0] == "restore" {
		if restoreOpts.file = flags.Arg(0); restoreOpts.file == "" {
			fmt.Fprintf(stderr, "restore needs the backup file\n\n%s", usage)
			return errUsage
		}
		// Options may also come after the file.
		if err := flags.Parse(flags.Args()[1:]); err != nil {
			return errUsage
		}
	}
	if args[0] == "backup" {
		if err := backupOpts.check(flags); err != nil {
			fmt.Fprintf(stderr, "%v\n\n%s", err, usage)
			return errUsage
		}
	}
	var monday time.Time
	if args[0] == "active-members" {
		var err error
		if monday, err = chosenWeek(week, time.Now()); err != nil {
			fmt.Fprintf(stderr, "%v\n\n%s", err, usage)
			return errUsage
		}
	}
	argument, wanted := commandArguments[args[0]]
	switch {
	case wanted && flags.NArg() == 0:
		fmt.Fprintf(stderr, "%s needs %s\n\n%s", args[0], argument, usage)
		return errUsage
	case wanted && flags.NArg() > 1:
		fmt.Fprintf(stderr, "unexpected argument %q\n\n%s", flags.Arg(1), usage)
		return errUsage
	case !wanted && flags.NArg() > 0:
		fmt.Fprintf(stderr, "unexpected argument %q\n\n%s", flags.Arg(0), usage)
		return errUsage
	}

	switch args[0] {
	case "serve", "worker":
		cfg, err := config.LoadApp()
		if err != nil {
			return err
		}
		log := newLogger(stdout, cfg.LogLevel)
		a, err := newApp(ctx, cfg, log, withWorker)
		if err != nil {
			return err
		}
		defer a.close()
		if args[0] == "worker" {
			return a.work(ctx)
		}
		return a.serve(ctx)
	case "migrate":
		return runMigrate(ctx, migrate, stdout)
	case "backup":
		return runBackup(ctx, backupOpts, stdout)
	case "restore":
		return runRestore(ctx, restoreOpts, stdout, stderr)
	case "reset-password":
		return resetPassword(ctx, flags.Arg(0), stdout, stderr)
	case "restore-workspace":
		return restoreWorkspace(ctx, flags.Arg(0), stdout, stderr)
	case "missing-files":
		return missingFiles(ctx, stdout, stderr)
	case "active-members":
		return activeMembers(ctx, monday, stdout, stderr)
	case "unread-notifications":
		return unreadNotifications(ctx, stdout, stderr)
	case "openapi":
		if onlyPaid {
			return printPaidOpenAPI(stdout)
		}
		return printOpenAPI(stdout)
	case "version":
		fmt.Fprintf(stdout, "%s (%s)\n", version.Version, edition)
		return nil
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
		return errUsage
	}
}

func newLogger(w io.Writer, level slog.Level) *slog.Logger {
	log := slog.New(httpapi.LogHandler{Handler: slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level})})
	slog.SetDefault(log)
	return log
}

// printOpenAPI describes the core, also in builds that contain more.
func printOpenAPI(w io.Writer) error { return printAPI(w, (&app{}).register) }

// printPaidOpenAPI describes what the code in ee/ adds.
func printPaidOpenAPI(w io.Writer) error {
	if newPaidParts == nil {
		return errors.New("this build has no paid features: use `go run -tags ee`")
	}
	parts, err := newPaidParts(paidDeps{log: slog.New(slog.DiscardHandler)})
	if err != nil {
		return err
	}
	return printAPI(w, func(api huma.API) {
		authed := httpapi.RequireUser(api, httpapi.SessionCookie{}, nil)
		parts.Register(paidRoutes{public: api, authed: authed, members: (*workspace.Service)(nil).MemberGroup(authed)})
	})
}

// printAPI needs no database for registering operations: handlers only run when called.
func printAPI(w io.Writer, register func(api huma.API)) error {
	out, err := httpapi.NewAPI(chi.NewRouter(), register).OpenAPI().YAML()
	if err != nil {
		return err
	}
	_, err = w.Write(out)
	return err
}
