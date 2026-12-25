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

	"github.com/go-chi/chi/v5"

	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/db"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/version"
)

const usage = `Usage: pacetion <command>

Commands:
  serve [-worker=false]  serve the web app and API, and run background jobs
  worker                 run background jobs only
  migrate                prepare the database, then exit
  openapi                print the API description, then exit
  version                print the version, then exit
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
	case err != nil:
		fmt.Fprintln(os.Stderr, "pacetion:", err)
		os.Exit(1)
	}
}

var errUsage = errors.New("usage")

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return errUsage
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, usage) }
	withWorker := true
	if args[0] == "serve" {
		flags.BoolVar(&withWorker, "worker", true, "also run background jobs")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return errUsage
	}
	if flags.NArg() > 0 {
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
		cfg, err := config.LoadMigrate()
		if err != nil {
			return err
		}
		return db.Migrate(ctx, cfg.OwnerDatabaseURL, cfg.DatabaseURL, newLogger(stdout, cfg.LogLevel))
	case "openapi":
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

func printOpenAPI(w io.Writer) error {
	// Registering operations needs no database: handlers only run when called.
	api := httpapi.NewAPI(chi.NewRouter(), (&app{}).register)
	out, err := api.OpenAPI().YAML()
	if err != nil {
		return err
	}
	_, err = w.Write(out)
	return err
}
