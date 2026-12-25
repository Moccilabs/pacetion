// Package saml lets people sign in with the identity provider of their company (SAML 2.0). It only
// proves who somebody is; the identity module does the rest (AD-10).
package saml

import (
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/ee/saml/store"
	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/identity"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/outbound"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

const (
	// ACSPath is where identity providers send people back to, below httpapi.Prefix. It is the
	// only operation that other sites may use.
	ACSPath = "/auth/saml/acs"

	// requestLifetime is how long somebody has to sign in at the identity provider.
	requestLifetime = 10 * time.Minute
)

// Options is what the service needs.
type Options struct {
	DB *tenancy.DB
	// BaseURL is the public address of the installation.
	BaseURL *url.URL
	License entitlement.Source
	Owners  identity.Owners
	Web     *outbound.Client
}

// Service keeps the connection to the identity provider. It implements identity.Provider.
type Service struct {
	db      *tenancy.DB
	baseURL *url.URL
	rule    *identity.PasswordRule
	web     *outbound.Client
	paid    *entitlement.Service
}

// New returns the service.
func New(o Options) *Service {
	s := &Service{db: o.DB, baseURL: o.BaseURL, web: o.Web}
	s.rule = identity.NewPasswordRule(o.Owners, s)
	s.paid = entitlement.New(license{o.License, s}).ForInstallation()
	return s
}

// Name implements identity.Provider.
func (*Service) Name() string { return "saml" }

// Offered implements identity.Provider. It does not ask for the license: a sign-in that is set up
// goes on after the end (AD-7).
func (s *Service) Offered(ctx context.Context) (bool, error) {
	if !s.isHTTPS() {
		return false, nil
	}
	offered := false
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		settings, err := store.New(tx).GetSettings(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		offered = settings.Enabled
		return err
	})
	return offered, err
}

// isHTTPS tells whether browsers can bring an answer back: the cookie for that needs https.
func (s *Service) isHTTPS() bool { return s.baseURL.Scheme == "https" }

func (s *Service) entityID() string { return s.baseURL.JoinPath("saml").String() }

func (s *Service) acs() string { return s.baseURL.JoinPath(httpapi.Prefix, ACSPath).String() }

// license is the license of the installation. Whoever has set SAML up once had one, so that a key
// without SAML counts like one that has ended: people can still sign in, and it can be turned off.
type license struct {
	entitlement.Source
	saml *Service
}

func (l license) State(ctx context.Context, workspaceID uuid.UUID, feature entitlement.Feature) (entitlement.State, error) {
	state, err := l.Source.State(ctx, workspaceID, feature)
	if err != nil || state != entitlement.None {
		return state, err
	}
	err = l.saml.db.InGlobal(ctx, func(tx pgx.Tx) error {
		_, err := store.New(tx).GetSettings(ctx)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return entitlement.None, nil
	}
	return entitlement.Ended, err
}
