package event_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"github.com/Moccilabs/pacetion/internal/platform/dbtest"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

type fixture struct {
	pool      *pgxpool.Pool
	db        *tenancy.DB
	jobs      *river.Client[pgx.Tx]
	events    *event.Publisher
	workspace uuid.UUID
}

func setup(t *testing.T, consumers ...event.Consumer) fixture {
	t.Helper()
	pool := dbtest.Pool(t, dbtest.New(t).AppURL())
	db := tenancy.New(pool)
	workers := river.NewWorkers()
	if err := event.AddWorkers(workers, db, consumers); err != nil {
		t.Fatal(err)
	}
	jobs, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Workers: workers, Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 5}},
		FetchCooldown: time.Millisecond, FetchPollInterval: 10 * time.Millisecond,
		RetryPolicy: retryNow{},
	})
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{pool: pool, db: db, jobs: jobs, events: event.NewPublisher(jobs), workspace: uuid.New()}
	if _, err := pool.Exec(t.Context(), "INSERT INTO workspaces (id, name, slug) VALUES ($1, 'Acme', 'acme')", f.workspace); err != nil {
		t.Fatal(err)
	}
	return f
}

type retryNow struct{}

func (retryNow) NextRetry(*rivertype.JobRow) time.Time { return time.Now() }

func (f fixture) publish(t *testing.T, e event.Event) error {
	t.Helper()
	e.WorkspaceID, e.SubjectType, e.SubjectID = f.workspace, "thing", uuid.New()
	return f.db.InWorkspace(t.Context(), f.workspace, func(tx pgx.Tx) error { return f.events.Publish(t.Context(), tx, e) })
}

func (f fixture) count(t *testing.T, query string) (n int) {
	t.Helper()
	if err := f.db.InWorkspace(t.Context(), f.workspace, func(tx pgx.Tx) error {
		return tx.QueryRow(t.Context(), query).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPublishWritesOneEventAndOneJobInTheTransaction(t *testing.T) {
	t.Parallel()
	f := setup(t)
	if err := f.publish(t, event.Event{Type: "thing.created"}); err != nil {
		t.Fatal(err)
	}
	rolledBack := errors.New("rolled back")
	err := f.db.InWorkspace(t.Context(), f.workspace, func(tx pgx.Tx) error {
		if err := f.events.Publish(t.Context(), tx, event.Event{WorkspaceID: f.workspace, Type: "thing.lost", SubjectID: uuid.New()}); err != nil {
			return err
		}
		return rolledBack
	})
	if !errors.Is(err, rolledBack) {
		t.Fatal(err)
	}
	if n := f.count(t, "SELECT count(*) FROM events"); n != 1 {
		t.Errorf("%d events, want 1", n)
	}
	if n := f.count(t, "SELECT count(*) FROM river_job WHERE kind = 'event.dispatch'"); n != 1 {
		t.Errorf("%d dispatch jobs, want 1", n)
	}
}

func TestDispatchReachesEveryConsumerOnce(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	handled := map[string][]event.Event{}
	failures := 0
	done := make(chan struct{}, 10)
	record := func(name string) event.Consumer {
		return event.Consumer{Name: name, Handle: func(_ context.Context, _ pgx.Tx, e event.Event) error {
			mu.Lock()
			defer mu.Unlock()
			if name == "flaky" && failures < 2 {
				failures++
				return errors.New("try again")
			}
			handled[name] = append(handled[name], e)
			done <- struct{}{}
			return nil
		}}
	}
	picky := record("picky")
	picky.Wants = func(t event.Type, imported bool) bool { return t == "thing.deleted" || imported }
	narrow := record("narrow")
	narrow.Only = map[event.Type][]string{"thing.renamed": {"color", "size"}}
	f := setup(t, record("steady"), record("flaky"), picky, narrow)
	if err := f.jobs.Start(context.WithoutCancel(t.Context())); err != nil {
		t.Fatal(err)
	}
	project := uuid.New()
	if err := f.publish(t, event.Event{Type: "thing.renamed", ProjectID: project, Changes: map[string]event.Change{"name": {Old: "a", New: "b"}}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Fatal("a consumer was not called")
		}
	}
	if err := f.jobs.Stop(context.WithoutCancel(t.Context())); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"steady", "flaky"} {
		if len(handled[name]) != 1 {
			t.Fatalf("%s handled %d events, want 1", name, len(handled[name]))
		}
		e := handled[name][0]
		if e.Type != "thing.renamed" || e.WorkspaceID != f.workspace || e.ProjectID != project || e.Changes["name"].Old != "a" || e.Changes["name"].New != "b" {
			t.Errorf("%s got %+v", name, e)
		}
	}
	if n := f.count(t, "SELECT count(*) FROM river_job WHERE kind = 'event.consume'"); n != 2 {
		t.Errorf("%d consumer jobs, want 2", n)
	}
}

func TestTriggeredEventsStopAtMaxDepth(t *testing.T) {
	t.Parallel()
	f := setup(t)
	if err := f.publish(t, event.Event{Type: "thing.created"}); err != nil {
		t.Fatal(err)
	}
	var cause event.Event
	if err := f.db.InWorkspace(t.Context(), f.workspace, func(tx pgx.Tx) error {
		return tx.QueryRow(t.Context(), "SELECT id, depth FROM events").Scan(&cause.ID, &cause.Depth)
	}); err != nil {
		t.Fatal(err)
	}
	for depth := 1; depth <= event.MaxDepth; depth++ {
		next := event.Event{Type: "thing.reacted"}.CausedBy(cause)
		if next.Depth != depth {
			t.Fatalf("depth = %d, want %d", next.Depth, depth)
		}
		if err := f.publish(t, next); err != nil {
			t.Fatal(err)
		}
		cause.Depth = next.Depth
	}
	if err := f.publish(t, event.Event{Type: "thing.reacted"}.CausedBy(cause)); !errors.Is(err, event.ErrTooDeep) {
		t.Errorf("got %v, want ErrTooDeep", err)
	}
}

func TestConsumerNamesAreUnique(t *testing.T) {
	t.Parallel()
	c := event.Consumer{Name: "twice"}
	if err := event.AddWorkers(river.NewWorkers(), nil, []event.Consumer{c, c}); err == nil {
		t.Error("two consumers share a name")
	}
}
