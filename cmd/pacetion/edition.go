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
	"github.com/Moccilabs/pacetion/internal/platform/export"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
	"github.com/Moccilabs/pacetion/internal/platform/quota"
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
	// exportPaidData adds the tables of the code in ee/ to the export of a workspace. The core has
	// them too, because all editions share one schema, but never fills them.
	exportPaidData = func(r *export.Registry) {
		r.LeaveOut("audit_entries", "the audit log, which only the paid edition keeps and exports")
		r.LeaveOut("cloud_customers", "Only for workspaces in the cloud: which customer of the payment provider they are.")
		r.LeaveOut("cloud_subscriptions", "Only for workspaces in the cloud: which plan they have. Invoices and the payment method are at the payment provider.")
	}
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
	limits   *quota.Limits
}

// paidParts is what the code in ee/ adds to the app.
type paidParts interface {
	// Entitlements says which paid features are allowed, and in the cloud how much of everything.
	Entitlements() *entitlement.Service
	// Features lists what of this is on in this installation, for GET /instance.
	Features(ctx context.Context) ([]string, error)
	// HasLicense tells whether somebody has installed a license key, whatever it is worth now.
	HasLicense(ctx context.Context) (bool, error)
	// Forget is called when the license may have changed.
	Forget()
	// SignIn proves who people are instead of a password.
	SignIn() identity.Provider
	Register(paidRoutes)
	// AddJobs adds background jobs. mailer is nil when the installation sends no email.
	AddJobs(cfg *river.Config, baseURL *url.URL, mailer emailSender) error
	// Queues are those of its jobs, next to the default one.
	Queues() map[string]river.QueueConfig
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
