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
	cloudplans "github.com/Moccilabs/pacetion/ee/cloud"
	"github.com/Moccilabs/pacetion/ee/license"
	"github.com/Moccilabs/pacetion/ee/sales"
	"github.com/Moccilabs/pacetion/ee/saml"
	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/identity"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/export"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
	"github.com/Moccilabs/pacetion/internal/platform/outbound"
	"github.com/Moccilabs/pacetion/internal/project"
	"github.com/Moccilabs/pacetion/internal/readmodel"
	"github.com/Moccilabs/pacetion/internal/workspace"
)

// Files with the ee build tag are the only place in the core that may import ee. Paid modules
// are added here.
func init() {
	edition = ee.Edition
	recorder := audit.NewRecorder(identity.Directory{}, workspace.Directory{}, project.Directory{})
	event.SetRecorder(recorder)
	exportPaidData = func(r *export.Registry) {
		audit.RegisterExport(r)
		cloudplans.RegisterExport(r)
	}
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
		parts := eeParts{Service: licenses, sales: seller, saml: saml.New(saml.Options{
			DB: d.db, BaseURL: d.cfg.BaseURL, License: licenses, Owners: workspace.Directory{},
			Web: outbound.New(d.cfg.PrivateAddresses, nil),
		}), audit: audit.New(d.db, licenses, recorder), describes: d.db == nil}
		if parts.plans, err = newPlans(d); err != nil {
			return nil, err
		}
		if d.cfg.Cloud != nil {
			// Nobody can have a license here, so only a plan can have the audit log.
			parts.audit = nil
			if parts.plans != nil {
				parts.audit = audit.NewForPlans(d.db, parts.plans, recorder)
			}
		}
		return parts, nil
	}
	paidUsage = license.Usage + cloudplans.Usage
	paidCommands["cloud"] = cloudCommand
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

// newPlans returns nil unless this is the cloud and has plans.
func newPlans(d paidDeps) (*cloudplans.Service, error) {
	cfg, err := cloudplans.LoadConfig(d.cfg.Getenv, d.cfg.Cloud != nil)
	if err != nil {
		return nil, err
	}
	if cfg == nil {
		if d.cfg.Cloud != nil {
			d.log.Warn("PACETION_CLOUD_PLANS_FILE is not set: workspaces have no plan, no limits and no audit log, and nobody can pay")
		}
		return nil, nil
	}
	return cloudplans.New(cloudplans.Options{
		DB: d.db, Jobs: d.jobs, Config: *cfg, BaseURL: d.cfg.BaseURL, Usage: d.limits, Workspaces: workspace.Directory{}, Users: identity.Directory{}, Log: d.log,
	}), nil
}

func cloudCommand(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	asCSV, err := cloudplans.ParseCommand(args, stderr)
	if err != nil {
		return errUsage
	}
	a, err := openApp(ctx, stderr)
	if err != nil {
		return err
	}
	defer a.close()
	return a.cloudStats(ctx, asCSV, stdout, stderr)
}

func (a *app) cloudStats(ctx context.Context, asCSV bool, stdout, stderr io.Writer) error {
	plans := a.paid.(eeParts).plans
	if plans == nil {
		return errors.New("this installation has no plans: the command needs cloud mode and PACETION_CLOUD_PLANS_FILE")
	}
	return plans.Stats(ctx, func(ctx context.Context) ([]readmodel.Team, error) {
		return readmodel.Directory{}.FourthWeek(ctx, a.db)
	}, asCSV, stdout, stderr)
}

type eeParts struct {
	*license.Service
	sales *sales.Service
	saml  *saml.Service
	audit *audit.Service      // nil in the cloud without plans
	plans *cloudplans.Service // nil outside of the cloud, and there without plans
	// describes is true when only the description of the API is made, which has everything.
	describes bool
}

func (p eeParts) Entitlements() *entitlement.Service {
	if p.plans != nil {
		return entitlement.ForPlans(p.plans)
	}
	return entitlement.New(p.Service)
}

func (p eeParts) Queues() map[string]river.QueueConfig {
	if p.plans == nil {
		return nil
	}
	return p.plans.Queues()
}

func (p eeParts) SignIn() identity.Provider { return p.saml }

func (p eeParts) Features(ctx context.Context) (features []string, err error) {
	if p.audit != nil {
		if features, err = p.audit.Features(ctx); err != nil {
			return nil, err
		}
	}
	if p.plans != nil {
		features = append(features, cloudplans.Feature)
	}
	return features, nil
}

func (p eeParts) Register(r paidRoutes) {
	p.Service.Register(r.authed, r.members)
	p.sales.Register(r.public)
	p.saml.Register(r.public, r.authed, r.cookie, r.accounts)
	if p.audit != nil {
		p.audit.Register(r.members)
	}
	if p.plans != nil || p.describes {
		p.plans.Register(r.public, r.members)
	}
}

func (p eeParts) AddJobs(cfg *river.Config, baseURL *url.URL, mailer emailSender) error {
	err := errors.Join(p.Service.AddJobs(cfg, identity.Directory{}, baseURL, mailer), p.sales.AddJobs(cfg, mailer), p.saml.AddJobs(cfg))
	if p.audit != nil {
		err = errors.Join(err, p.audit.AddJobs(cfg))
	}
	if p.plans != nil {
		err = errors.Join(err, p.plans.AddJobs(cfg, mailer))
	}
	return err
}
