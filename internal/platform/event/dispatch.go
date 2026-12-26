package event

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// Consumer reacts to events, for example by filling the inbox or calling a webhook.
type Consumer struct {
	// Name identifies the consumer in queued jobs, so it never changes.
	Name string
	// Wants says which types of events reach Handle, also of those that an import causes by the
	// thousand. Every one that does costs a job. Without it, all of them do.
	Wants func(t Type, imported bool) bool
	// Only names, for a type of event, the fields that it matters for. One that changes none of them
	// costs no job either.
	Only map[Type][]string
	// Handle runs inside the event's workspace. Its database changes and the job's
	// completion commit together. Anything outside the database can run again after
	// a failure, so it has to use the event ID to recognize repeats.
	Handle func(ctx context.Context, tx pgx.Tx, e Event) error
}

type dispatchArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	EventID     uuid.UUID `json:"event_id"`
	Type        Type      `json:"type"`
	Imported    bool      `json:"imported,omitempty"`
	Fields      []string  `json:"fields,omitempty"` // of the changes, missing in jobs from before
}

func (dispatchArgs) Kind() string { return "event.dispatch" }

type consumeArgs struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	EventID     uuid.UUID `json:"event_id"`
	Consumer    string    `json:"consumer"`
}

func (consumeArgs) Kind() string { return "event.consume" }

// AddWorkers registers the jobs that deliver events to the consumers.
func AddWorkers(workers *river.Workers, db *tenancy.DB, consumers []Consumer) error {
	byName := make(map[string]Consumer, len(consumers))
	for _, c := range consumers {
		if _, ok := byName[c.Name]; ok || c.Name == "" {
			return fmt.Errorf("event: consumer name %q is empty or used twice", c.Name)
		}
		byName[c.Name] = c
	}
	return errors.Join(
		river.AddWorkerSafely(workers, &dispatchWorker{db: db, consumers: consumers}),
		river.AddWorkerSafely(workers, &consumeWorker{db: db, consumers: byName}),
	)
}

type dispatchWorker struct {
	river.WorkerDefaults[dispatchArgs]
	db        *tenancy.DB
	consumers []Consumer
}

func (w *dispatchWorker) Work(ctx context.Context, job *river.Job[dispatchArgs]) error {
	var params []river.InsertManyParams
	for _, c := range w.consumers {
		if c.Wants != nil && !c.Wants(job.Args.Type, job.Args.Imported) {
			continue
		}
		if only, ok := c.Only[job.Args.Type]; ok && len(job.Args.Fields) > 0 && !slices.ContainsFunc(job.Args.Fields, func(field string) bool { return slices.Contains(only, field) }) {
			continue
		}
		params = append(params, river.InsertManyParams{
			Args: consumeArgs{WorkspaceID: job.Args.WorkspaceID, EventID: job.Args.EventID, Consumer: c.Name},
			// What people do goes before the thousands of events of an import here, too.
			InsertOpts: &river.InsertOpts{Priority: job.Priority},
		})
	}
	if len(params) == 0 {
		return nil
	}
	return w.db.InWorkspace(ctx, job.Args.WorkspaceID, func(tx pgx.Tx) error {
		if _, err := river.ClientFromContext[pgx.Tx](ctx).InsertManyTx(ctx, tx, params); err != nil {
			return err
		}
		// Completing in the same transaction means a retry never queues consumers twice.
		_, err := river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
}

type consumeWorker struct {
	river.WorkerDefaults[consumeArgs]
	db        *tenancy.DB
	consumers map[string]Consumer
}

func (w *consumeWorker) Work(ctx context.Context, job *river.Job[consumeArgs]) error {
	consumer, ok := w.consumers[job.Args.Consumer]
	if !ok {
		return river.JobCancel(fmt.Errorf("consumer %q no longer exists", job.Args.Consumer))
	}
	return w.db.InWorkspace(ctx, job.Args.WorkspaceID, func(tx pgx.Tx) error {
		e, err := load(ctx, tx, job.Args.EventID)
		if errors.Is(err, pgx.ErrNoRows) {
			return river.JobCancel(errors.New("the event is gone, together with its workspace"))
		}
		if err != nil {
			return fmt.Errorf("load event: %w", err)
		}
		if err := consumer.Handle(ctx, tx, e); err != nil {
			return err
		}
		_, err = river.JobCompleteTx[*riverpgxv5.Driver](ctx, tx, job)
		return err
	})
}
