package cloud

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/ee/billing"
	"github.com/Moccilabs/pacetion/ee/cloud/store"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/mail"
	"github.com/Moccilabs/pacetion/internal/platform/quota"
)

// Queue is for the jobs that wait for the payment provider. They have few workers, so that a slow
// answer keeps nothing else from running. Together with the requests that ask it, they hold
// QueueWorkers connections to the database at most.
const (
	Queue        = "billing"
	QueueWorkers = 2
)

const (
	pageSize     = 100
	checkTimeout = 30 * time.Minute // for one or two questions for every customer
)

// Mailer sends one email.
type Mailer interface {
	Send(ctx context.Context, m mail.Message) error
}

func (s *Service) queue(ctx context.Context, tx pgx.Tx, args river.JobArgs) error {
	if _, err := s.Jobs().InsertTx(ctx, tx, args, nil); err != nil {
		return fmt.Errorf("queue %s: %w", args.Kind(), err)
	}
	return nil
}

// AddJobs adds the jobs that follow what happens at the provider, and the check that finds once a day
// what no report has told. mailer is nil when the installation sends no email.
func (s *Service) AddJobs(cfg *river.Config, mailer Mailer) error {
	cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(river.PeriodicInterval(24*time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return plansArgs{}, nil }, &river.PeriodicJobOpts{RunOnStart: true}))
	if s.Config.Provider != nil {
		cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(river.PeriodicInterval(24*time.Hour),
			func() (river.JobArgs, *river.InsertOpts) { return checkArgs{}, nil }, &river.PeriodicJobOpts{RunOnStart: true}))
	}
	return errors.Join(
		river.AddWorkerSafely(cfg.Workers, &syncWorker{service: s}),
		river.AddWorkerSafely(cfg.Workers, &checkWorker{service: s}),
		river.AddWorkerSafely(cfg.Workers, &plansWorker{service: s}),
		river.AddWorkerSafely(cfg.Workers, &graceWorker{service: s}),
		river.AddWorkerSafely(cfg.Workers, &failedWorker{service: s, mails: mailer != nil}),
		river.AddWorkerSafely(cfg.Workers, &emailWorker{service: s, mailer: mailer}),
	)
}

// Queues returns the queues that a process with these jobs works on.
func (s *Service) Queues() map[string]river.QueueConfig {
	return map[string]river.QueueConfig{Queue: {MaxWorkers: QueueWorkers}}
}

// syncArgs makes one workspace follow the provider.
type syncArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
}

func (syncArgs) Kind() string                 { return "billing.sync" }
func (syncArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: Queue} }

type syncWorker struct {
	river.WorkerDefaults[syncArgs]
	service *Service
}

func (w *syncWorker) Work(ctx context.Context, job *river.Job[syncArgs]) error {
	if w.service.Config.Provider == nil {
		return nil // somebody has removed all plans with a price
	}
	_, err := w.service.sync(ctx, job.Args.WorkspaceID)
	return err
}

// checkArgs compares all customers with the provider.
type checkArgs struct{}

func (checkArgs) Kind() string { return "billing.check" }

// InsertOpts implements river.JobArgsWithInsertOpts. A restart starts no second check on the same day.
func (checkArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: Queue, UniqueOpts: river.UniqueOpts{ByPeriod: 24 * time.Hour}}
}

type checkWorker struct {
	river.WorkerDefaults[checkArgs]
	service *Service
}

func (*checkWorker) Timeout(*river.Job[checkArgs]) time.Duration { return checkTimeout }

// Work goes on after a failure for one customer, and fails in the end, so that it runs again.
func (w *checkWorker) Work(ctx context.Context, _ *river.Job[checkArgs]) error {
	s := w.service
	if s.Config.Provider == nil {
		return nil
	}
	var problems []error
	err := s.eachCustomer(ctx, func(c store.ListCustomersRow) error {
		if err := s.check(ctx, c); err != nil {
			problems = append(problems, fmt.Errorf("workspace %s: %w", c.WorkspaceID, err))
		}
		return ctx.Err()
	})
	return errors.Join(append(problems, err)...)
}

func (s *Service) eachCustomer(ctx context.Context, fn func(store.ListCustomersRow) error) error {
	var after uuid.UUID
	for {
		var page []store.ListCustomersRow
		if err := s.DB.InGlobal(ctx, func(tx pgx.Tx) (err error) {
			page, err = store.New(tx).ListCustomers(ctx, store.ListCustomersParams{Provider: s.Config.Provider.Name(), After: after, MaxRows: pageSize})
			return err
		}); err != nil || len(page) == 0 {
			return err
		}
		after = page[len(page)-1].WorkspaceID
		for _, c := range page {
			if err := fn(c); err != nil {
				return err
			}
		}
	}
}

// check repairs what a lost report has left, and tells the provider how many people it charges for.
// Nobody pays for a workspace that they have deleted.
func (s *Service) check(ctx context.Context, c store.ListCustomersRow) error {
	if c.Archived {
		found, err := s.Config.Provider.Current(ctx, c.CustomerID)
		if err != nil && !errors.Is(err, billing.ErrNoCustomer) {
			return err
		}
		for _, one := range found {
			if lives(string(one.Status)) {
				if err := s.Config.Provider.Cancel(ctx, one.ID); err != nil {
					return fmt.Errorf("cancel the subscription of a deleted workspace: %w", err)
				}
				s.Log.InfoContext(ctx, "cancelled the subscription of a deleted workspace", "workspace_id", c.WorkspaceID)
			}
		}
	}
	live, err := s.sync(ctx, c.WorkspaceID)
	if err != nil || live == nil {
		return err
	}
	seats, err := s.seats(ctx, c.WorkspaceID)
	if err != nil || seats == live.Seats {
		return err
	}
	if err := s.Config.Provider.SetSeats(ctx, live.ID, seats); err != nil {
		return fmt.Errorf("tell the payment provider the number of seats: %w", err)
	}
	return nil
}

// seats returns for how many people a workspace pays, which is never nobody.
func (s *Service) seats(ctx context.Context, workspaceID uuid.UUID) (seats int64, err error) {
	err = s.DB.InWorkspace(ctx, workspaceID, func(tx pgx.Tx) error {
		seats, err = s.Usage.Used(ctx, tx, workspaceID, quota.Seats)
		return err
	})
	return max(seats, 1), err
}

// plansArgs warns of workspaces whose plan is no longer in the file. It asks nobody.
type plansArgs struct{}

func (plansArgs) Kind() string                 { return "billing.check_plans" }
func (plansArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: Queue} }

type plansWorker struct {
	river.WorkerDefaults[plansArgs]
	service *Service
}

func (w *plansWorker) Work(ctx context.Context, _ *river.Job[plansArgs]) error {
	s := w.service
	var customers []uuid.UUID
	// Also without a provider: that is when somebody has removed all plans with a price.
	err := s.DB.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		customers, err = store.New(tx).ListPayingWorkspaces(ctx)
		return err
	})
	if err != nil {
		return err
	}
	removed := map[string]int{}
	for _, id := range customers {
		if err = s.DB.InWorkspace(ctx, id, func(tx pgx.Tx) error {
			row, err := load(ctx, tx, id)
			if err != nil || !lives(row.Status) {
				return err
			}
			paid, err := s.subscribedTo(row)
			if err == nil && !paid.known {
				removed[paid.plan.ID]++
			}
			return err
		}); err != nil {
			break
		}
	}
	for id, workspaces := range removed {
		s.Log.WarnContext(ctx, "a plan is no longer in the file with the plans, but workspaces still pay for it: they keep it as it was", "plan", id, "workspaces", workspaces)
	}
	return err
}

// graceArgs tells that a workspace has the free plan because a payment is open for too long. The plan
// itself needs no job for that: currentOf looks at the time.
type graceArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	FailedAt    time.Time `json:"failed_at"`
}

func (graceArgs) Kind() string { return "billing.grace_over" }
func (a graceArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: Queue, ScheduledAt: a.FailedAt.Add(grace)}
}

type graceWorker struct {
	river.WorkerDefaults[graceArgs]
	service *Service
}

func (w *graceWorker) Work(ctx context.Context, job *river.Job[graceArgs]) error {
	s, id := w.service, job.Args.WorkspaceID
	if early := time.Until(job.Args.FailedAt.Add(grace)); early > 0 {
		return river.JobSnooze(early) // the clock of the database is ahead
	}
	return s.DB.InWorkspace(ctx, id, func(tx pgx.Tx) error {
		row, err := store.New(tx).EndGrace(ctx, store.EndGraceParams{WorkspaceID: id, FailedAt: job.Args.FailedAt})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("end the days of grace: %w", err)
		}
		paid, err := s.subscribedTo(row)
		if err != nil {
			return err
		}
		return s.publish(ctx, tx, id, map[string]event.Change{"plan": {Old: paid.plan.Name, New: s.Config.Plans.free.Name}})
	})
}

// failedArgs tells the owners of a workspace that a payment failed.
type failedArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
}

func (failedArgs) Kind() string { return "billing.payment_failed" }

type failedWorker struct {
	river.WorkerDefaults[failedArgs]
	service *Service
	mails   bool
}

func (w *failedWorker) Work(ctx context.Context, job *river.Job[failedArgs]) error {
	if !w.mails {
		return nil // the page says it, too
	}
	id := job.Args.WorkspaceID
	return w.service.DB.InWorkspace(ctx, id, func(tx pgx.Tx) error {
		owners, err := w.service.Workspaces.OwnersOf(ctx, tx, id)
		if err != nil {
			return err
		}
		// One job each, so that a failure for one of them sends nobody a second email.
		for _, owner := range owners {
			if err := w.service.queue(ctx, tx, emailArgs{WorkspaceID: id, UserID: owner}); err != nil {
				return err
			}
		}
		return nil
	})
}

type emailArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	UserID      uuid.UUID `json:"user_id"`
}

func (emailArgs) Kind() string { return "billing.payment_failed_email" }

type emailWorker struct {
	river.WorkerDefaults[emailArgs]
	service *Service
	mailer  Mailer
}

func (w *emailWorker) Work(ctx context.Context, job *river.Job[emailArgs]) error {
	if w.mailer == nil {
		return river.JobCancel(errors.New("SMTP is no longer configured"))
	}
	s, id := w.service, job.Args.WorkspaceID
	var to string
	var m mail.Message
	err := s.DB.InWorkspace(ctx, id, func(tx pgx.Tx) error {
		row, err := load(ctx, tx, id)
		if err != nil || row.Status != string(billing.PastDue) {
			return err // paid before the email went out
		}
		name, slug, _, ok, err := s.Workspaces.About(ctx, tx, id)
		if err != nil || !ok {
			return err
		}
		owners, err := s.Workspaces.OwnersOf(ctx, tx, id)
		if err != nil || !slices.Contains(owners, job.Args.UserID) {
			return err
		}
		if to, _, err = s.Users.Contact(ctx, tx, job.Args.UserID); err != nil {
			return err
		}
		now, err := s.currentOf(row)
		if err != nil {
			return err
		}
		m = composeFailed(name, now.plan.Name, s.Config.Plans.free.Name, *graceEnds(row), s.page(slug, ""))
		return nil
	})
	if err != nil || to == "" {
		return err
	}
	// If this process dies after sending, the next attempt sends the same email, and mail programs
	// show it only once.
	m.To, m.ID = to, fmt.Sprintf("payment-failed-%d", job.ID)
	return w.mailer.Send(ctx, m)
}

func composeFailed(workspace, plan, free string, until time.Time, page string) mail.Message {
	day := until.UTC().Format("2 January 2006")
	return mail.Message{
		Subject: "The payment for " + workspace + " failed",
		Text: fmt.Sprintf(`The last payment for the %s plan of %s failed.

Update the payment by %s:

%s

After that, the workspace is on the %s plan. Nothing is deleted, and everybody can go on working with what is there. Only over the limits of that plan, nobody can add members, projects or files.

You get this email because you own this workspace.
`, plan, workspace, day, page, free),
	}
}

// page returns the address of the billing page. checkout says how somebody comes back to it.
func (s *Service) page(slug, checkout string) string {
	address := s.BaseURL.JoinPath(slug, "settings", "billing")
	if checkout != "" {
		address.RawQuery = url.Values{"checkout": {checkout}}.Encode()
	}
	return address.String()
}
