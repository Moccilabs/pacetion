package main

import (
	"context"
	"io"
	"log/slog"
	"net/url"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/identity"
	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// The core never depends on code in ee/ (AD-7). ee.go sets these in builds with the `ee` tag.
var (
	// edition tells which code this binary contains.
	edition = "core"
	// newPaidParts is nil in the core.
	newPaidParts func(d paidDeps) (paidParts, error)
	// paidCommands get their arguments without their own name, and return errUsage after they
	// have explained what is wrong with them.
	paidCommands = map[string]func(ctx context.Context, args []string, stdout, stderr io.Writer) error{}
	paidUsage    string
	// paidCrossOrigin is the path where identity providers of other sites send people back to.
	paidCrossOrigin string
)

// paidDeps is what the code in ee/ gets from the app.
type paidDeps struct {
	cfg config.App
	db  *tenancy.DB
	log *slog.Logger
	// jobs is nil until the app is complete.
	jobs     func() *river.Client[pgx.Tx]
	runsJobs bool // in this process
}

// paidParts is what the code in ee/ adds to the app.
type paidParts interface {
	// Source knows which paid features are allowed.
	entitlement.Source
	// Forget is called when the license may have changed.
	Forget()
	// SignIn proves who people are instead of a password.
	SignIn() identity.Provider
	Register(paidRoutes)
	// AddJobs adds background jobs. mailer is nil when the installation sends no email.
	AddJobs(cfg *river.Config, baseURL *url.URL, mailer emailSender) error
}

// paidRoutes is where the code in ee/ adds its operations: for everyone, for signed-in users, and
// for members of a workspace.
type paidRoutes struct {
	public, authed, members huma.API

	cookie   httpapi.SessionCookie
	accounts *identity.Service
}

type emailSender interface {
	Send(ctx context.Context, m mail.Message) error
}
