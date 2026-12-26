// Package cloud is what a workspace in the cloud pays for (E17): plans with limits and features, and the
// subscriptions that people make at the payment provider.
//
// The provider reports that something has changed, and Pacetion then asks what is true now. So it
// does not matter in which order reports come, or whether one of them comes twice or never: a daily
// check asks about everybody. No plan and no missing payment ever takes data away, or keeps people
// from reading, changing and exporting what they have (INV-4). Card data never reaches this server.
package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/ee/billing"
	"github.com/Moccilabs/pacetion/ee/cloud/store"
	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/platform/export"
	"github.com/Moccilabs/pacetion/internal/platform/quota"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

const (
	// grace is how long a workspace keeps its plan after a payment has failed.
	grace = 7 * 24 * time.Hour
	// waiting is how long people see that a payment is open which nobody has made.
	waiting = 24 * time.Hour
)

const (
	envPlans         = "PACETION_CLOUD_PLANS_FILE"
	envProvider      = "PACETION_BILLING_PROVIDER"
	envSecretKey     = "PACETION_BILLING_SECRET_KEY"
	envWebhookSecret = "PACETION_BILLING_WEBHOOK_SECRET"
	envAPIURL        = "PACETION_BILLING_API_URL"
)

// Config is what the product owner decides.
type Config struct {
	Plans    Plans
	Provider billing.Subscriptions // may be nil when no plan costs anything
}

// LoadConfig returns nil without a file with plans: then nothing has a limit, and nobody pays. isCloud
// tells whether this is the cloud. The error names every problem.
func LoadConfig(getenv func(string) string, isCloud bool) (*Config, error) {
	if getenv == nil {
		return nil, nil
	}
	read := func(name string) string { return strings.TrimSpace(getenv(name)) }
	path := read(envPlans)
	if path == "" {
		for _, name := range []string{envProvider, envSecretKey, envWebhookSecret, envAPIURL} {
			if read(name) != "" {
				return nil, fmt.Errorf("%s needs %s, the file with the plans", name, envPlans)
			}
		}
		return nil, nil
	}
	if !isCloud {
		return nil, fmt.Errorf("%s is only for cloud mode: an installation of your own has no plans and no limits", envPlans)
	}
	plans, err := LoadPlans(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", envPlans, err)
	}
	cfg := &Config{Plans: plans}
	if !plans.charges() && read(envProvider) == "" {
		return cfg, nil
	}
	var problems []error
	for _, name := range []string{envSecretKey, envWebhookSecret} {
		if read(name) == "" {
			problems = append(problems, fmt.Errorf("%s is missing: it is needed as soon as a plan has a price", name))
		}
	}
	cfg.Provider, err = billing.OpenSubscriptions(read(envProvider), billing.Connection{
		SecretKey: read(envSecretKey), WebhookSecret: read(envWebhookSecret), APIURL: strings.TrimRight(read(envAPIURL), "/"),
	})
	if err != nil {
		problems = append(problems, fmt.Errorf("%s: %w", envProvider, err))
	}
	return cfg, errors.Join(problems...)
}

// Workspaces is what this package needs to know about workspaces.
type Workspaces interface {
	About(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (name, slug, timezone string, ok bool, err error)
	OwnersOf(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) ([]uuid.UUID, error)
}

// Users is what this package needs to know about accounts.
type Users interface {
	Contact(ctx context.Context, tx pgx.Tx, id uuid.UUID) (email, timezone string, err error)
}

// Options has what the service needs.
type Options struct {
	DB *tenancy.DB
	// Jobs is nil until the app is complete.
	Jobs    func() *river.Client[pgx.Tx]
	Config  Config
	BaseURL *url.URL
	// Usage counts what a workspace has.
	Usage      *quota.Limits
	Workspaces Workspaces
	Users      Users
	Log        *slog.Logger
}

// Service is the entitlement.Plans of the cloud.
type Service struct {
	Options
	// slots has room for QueueWorkers questions to the provider that hold a connection to the database.
	slots chan struct{}
}

// New returns the service. It sends no request yet.
func New(o Options) *Service { return &Service{o, make(chan struct{}, QueueWorkers)} }

// current is what a workspace has at this moment.
type current struct {
	plan Plan
	// pays is false on the free plan, also when a payment has been open for too long.
	pays bool
	// known is false when the plan is no longer in the file.
	known bool
}

// lives tells whether the provider goes on with a subscription.
func lives(status string) bool {
	return status != "" && status != string(billing.Ended) && status != statusNone
}

const statusNone = "none"

func (s *Service) currentOf(row store.CloudSubscription) (current, error) {
	free := current{plan: s.Config.Plans.free, known: true}
	if !lives(row.Status) || graceEnds(row) != nil && time.Now().After(*graceEnds(row)) {
		return free, nil
	}
	return s.subscribedTo(row)
}

// subscribedTo returns the plan of a subscription that goes on, also when a payment is open for too long.
func (s *Service) subscribedTo(row store.CloudSubscription) (current, error) {
	if plan, ok := s.Config.Plans.byProduct(*row.Product); ok {
		return current{plan: plan, pays: true, known: true}, nil
	}
	var plan Plan
	if err := json.Unmarshal(row.Plan, &plan); err != nil {
		return current{}, fmt.Errorf("read the plan of a workspace: %w", err)
	}
	return current{plan: plan, pays: true}, nil
}

// graceEnds returns when a workspace falls back to the free plan because of an open payment.
func graceEnds(row store.CloudSubscription) *time.Time {
	if row.FailedAt == nil {
		return nil
	}
	ends := row.FailedAt.Add(grace)
	return &ends
}

// load returns what is stored about a workspace. Without a row, it has never paid. tx is inside it.
func load(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (store.CloudSubscription, error) {
	row, err := store.New(tx).GetSubscription(ctx, workspaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.CloudSubscription{WorkspaceID: workspaceID, Status: statusNone}, nil
	}
	if err != nil {
		return row, fmt.Errorf("load the subscription: %w", err)
	}
	return row, nil
}

// Limit implements quota.Source.
func (s *Service) Limit(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, kind quota.Kind) (*quota.Limit, error) {
	row, err := load(ctx, tx, workspaceID)
	if err != nil {
		return nil, err
	}
	now, err := s.currentOf(row)
	if err != nil {
		return nil, err
	}
	most, limited := now.plan.Limits[kind]
	if !limited {
		return nil, nil
	}
	return &quota.Limit{Plan: now.plan.Name, Max: most}, nil
}

// State implements entitlement.Source. For no workspace, it tells whether any plan has the feature.
func (s *Service) State(ctx context.Context, workspaceID uuid.UUID, feature entitlement.Feature) (state entitlement.State, err error) {
	if workspaceID == uuid.Nil {
		if s.Config.Plans.offers(feature) {
			return entitlement.Active, nil
		}
		return entitlement.None, nil
	}
	err = s.DB.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) (err error) {
		state, err = s.StateIn(ctx, tx, workspaceID, feature)
		return err
	})
	return state, err
}

// StateIn implements entitlement.Plans. What a workspace had once has ended: people can still read
// what is there (INV-4, AD-7).
func (s *Service) StateIn(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, feature entitlement.Feature) (entitlement.State, error) {
	row, err := load(ctx, tx, workspaceID)
	if err != nil {
		return entitlement.None, err
	}
	now, err := s.currentOf(row)
	switch {
	case err != nil:
		return entitlement.None, err
	case now.plan.includes(feature):
		return entitlement.Active, nil
	case slices.Contains(row.Features, string(feature)):
		return entitlement.Ended, nil
	}
	return entitlement.None, nil
}

// Ended returns when the subscription of a workspace ended, or nil if there is none or it goes on.
func (s *Service) Ended(ctx context.Context, workspaceID uuid.UUID) (at *time.Time, err error) {
	err = s.DB.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		row, err := load(ctx, tx, workspaceID)
		if err != nil {
			return err
		}
		if at = row.EndedAt; lives(row.Status) {
			if at = graceEnds(row); at != nil && at.After(time.Now()) {
				at = nil
			}
		}
		return nil
	})
	return at, err
}

// Feature is listed by GET /instance when workspaces have plans.
const Feature = "billing"

// RegisterExport says why these tables are not in the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.LeaveOut("cloud_customers", "Only for workspaces in the cloud: which customer of the payment provider they are.")
	r.LeaveOut("cloud_subscriptions", "Only for workspaces in the cloud: which plan they have. Invoices and the payment method are at the payment provider.")
}
