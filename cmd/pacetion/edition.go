package main

import (
	"context"
	"io"
	"log/slog"
	"net/url"

	"github.com/danielgtaylor/huma/v2"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// The core never depends on code in ee/ (AD-7). ee.go sets these in builds with the `ee` tag.
var (
	// edition tells which code this binary contains.
	edition = "core"
	// newPaidParts is nil in the core.
	newPaidParts func(db *tenancy.DB, log *slog.Logger) paidParts
	// paidCommands get their arguments without their own name, and return errUsage after they
	// have explained what is wrong with them.
	paidCommands = map[string]func(args []string, stdout, stderr io.Writer) error{}
	paidUsage    string
)

// paidParts is what the code in ee/ adds to the app.
type paidParts interface {
	// Source knows which paid features are allowed.
	entitlement.Source
	// Forget is called when the license may have changed.
	Forget()
	// Register adds operations for signed-in users, and for members of a workspace.
	Register(authed, members huma.API)
	// AddJobs adds background jobs. mailer is nil when the installation sends no email.
	AddJobs(cfg *river.Config, baseURL *url.URL, mailer emailSender) error
}

type emailSender interface {
	Send(ctx context.Context, m mail.Message) error
}
