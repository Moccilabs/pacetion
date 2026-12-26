//go:build ee

package main

import (
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"time"

	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/ee"
	"github.com/Moccilabs/pacetion/ee/audit"
	"github.com/Moccilabs/pacetion/ee/license"
	"github.com/Moccilabs/pacetion/ee/sales"
	"github.com/Moccilabs/pacetion/ee/saml"
	"github.com/Moccilabs/pacetion/internal/identity"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
	"github.com/Moccilabs/pacetion/internal/platform/outbound"
	"github.com/Moccilabs/pacetion/internal/project"
	"github.com/Moccilabs/pacetion/internal/workspace"
)

// Files with the ee build tag are the only place in the core that may import ee. Paid modules
// are added here.
func init() {
	edition = ee.Edition
	recorder := audit.NewRecorder(identity.Directory{}, workspace.Directory{}, project.Directory{})
	event.SetRecorder(recorder)
	exportPaidData = audit.RegisterExport
	newPaidParts = func(d paidDeps) (paidParts, error) {
		if license.AcceptsTestKeys {
			d.log.Warn("this build is for tests only: it accepts license keys that anyone can make")
		}
		cfg, err := sales.LoadConfig(d.cfg.Getenv, d.cfg.SMTP != nil)
		if err != nil {
			return nil, err
		}
		seller, err := sales.New(d.db, d.jobs, cfg, d.runsJobs, d.log)
		if err != nil {
			return nil, err
		}
		licenses := license.New(d.db, license.Keys())
		return eeParts{licenses, seller, saml.New(saml.Options{
			DB: d.db, BaseURL: d.cfg.BaseURL, License: licenses, Owners: workspace.Directory{},
			Web: outbound.New(d.cfg.PrivateAddresses, nil),
		}), audit.New(d.db, licenses, recorder)}, nil
	}
	paidUsage = license.Usage
	paidCrossOrigin = saml.ACSPath
	paidCommands["license"] = func(ctx context.Context, args []string, stdout, stderr io.Writer) error {
		command, isSales, err := sales.ParseCommand(args, stderr)
		switch {
		case err != nil:
		case isSales:
			err = runSales(ctx, command, stdout, stderr)
		default:
			err = license.Command{Stdin: os.Stdin, Stdout: stdout, Stderr: stderr, Now: time.Now, Keys: license.Keys()}.Run(args)
		}
		if errors.Is(err, license.ErrUsage) {
			return errUsage
		}
		return err
	}
}

func runSales(ctx context.Context, command sales.Command, stdout, stderr io.Writer) error {
	a, err := openApp(ctx, stderr)
	if err != nil {
		return err
	}
	defer a.close()
	var mailer sales.Mailer
	if a.cfg.SMTP != nil {
		mailer = mail.NewSender(a.cfg.SMTP.URL, a.cfg.SMTP.From)
	}
	return command.Run(ctx, a.paid.(eeParts).sales, mailer, stdout, stderr)
}

type eeParts struct {
	*license.Service
	sales *sales.Service
	saml  *saml.Service
	audit *audit.Service
}

func (p eeParts) SignIn() identity.Provider { return p.saml }

func (p eeParts) Features(ctx context.Context) ([]string, error) { return p.audit.Features(ctx) }

func (p eeParts) Register(r paidRoutes) {
	p.Service.Register(r.authed, r.members)
	p.sales.Register(r.public)
	p.saml.Register(r.public, r.authed, r.cookie, r.accounts)
	p.audit.Register(r.members)
}

func (p eeParts) AddJobs(cfg *river.Config, baseURL *url.URL, mailer emailSender) error {
	return errors.Join(p.Service.AddJobs(cfg, identity.Directory{}, baseURL, mailer), p.sales.AddJobs(cfg, mailer), p.saml.AddJobs(cfg), p.audit.AddJobs(cfg))
}
