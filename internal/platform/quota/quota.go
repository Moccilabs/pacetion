// Package quota refuses to add more of something than the plan of a workspace has room for (E17).
// Whoever adds holds the lock of that kind until the end of the transaction, so that two people
// never take the last place together. What is there already is never touched (INV-4).
//
// An installation without plans has no limits. It counts nothing but the size of files.
package quota

import (
	"context"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

// Kind is something that a plan can limit. The names are stored and part of the API.
type Kind string

const (
	// Seats are the members who are not guests, and the open invites for more of them.
	Seats Kind = "seats"
	// Projects are those that are not archived.
	Projects Kind = "projects"
	// Storage is the size of all files, in bytes.
	Storage Kind = "storage"
)

// Kinds lists all of them, in the order in which people see them.
func Kinds() []Kind { return []Kind{Seats, Projects, Storage} }

// Limit is how much of a kind a plan has room for.
type Limit struct {
	Plan string // its name
	Max  int64
}

// Source knows the limits. entitlement.Service is one.
type Source interface {
	// Limit returns nil when there is none. tx is inside the workspace.
	Limit(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, kind Kind) (*Limit, error)
}

// Counter counts what a workspace has. tx is inside the workspace.
type Counter func(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (int64, error)

// Limits is what the modules ask that add something. The zero value has no limits.
type Limits struct {
	source   Source
	counters map[Kind]Counter
}

// New returns limits that nobody knows yet.
func New() *Limits { return &Limits{counters: map[Kind]Counter{Storage: stored}} }

// From says who knows the limits. Without a call, there are none.
func (l *Limits) From(source Source) { l.source = source }

// Count says how to count a kind. The module that owns the things calls it.
func (l *Limits) Count(kind Kind, counter Counter) { l.counters[kind] = counter }

// Used returns how much a workspace has. tx is inside the workspace.
func (l *Limits) Used(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, kind Kind) (int64, error) {
	counter, ok := l.counters[kind]
	if !ok {
		return 0, fmt.Errorf("nobody counts %s", kind)
	}
	return counter(ctx, tx, workspaceID)
}

// Held is the lock on one kind of one workspace. It ends with the transaction.
type Held struct {
	limits      *Limits
	tx          pgx.Tx
	workspaceID uuid.UUID
	kind        Kind
	limit       *Limit
	before      int64
}

// Hold waits until nobody else adds something of this kind. It comes before the adding, and Check
// after it.
func (l *Limits) Hold(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, kind Kind) (*Held, error) {
	h := &Held{limits: l, tx: tx, workspaceID: workspaceID, kind: kind}
	if l == nil || l.source == nil {
		return h, nil
	}
	if err := Add(ctx, tx, workspaceID, kind, 0); err != nil {
		return nil, err
	}
	var err error
	if h.limit, err = l.source.Limit(ctx, tx, workspaceID, kind); err != nil || h.limit == nil {
		return h, err
	}
	h.before, err = l.Used(ctx, tx, workspaceID, kind)
	return h, err
}

// Check returns a problem if there is now more than the plan has room for. The transaction then has
// to end without a change.
func (h *Held) Check(ctx context.Context) error {
	if h.limit == nil {
		return nil
	}
	now, err := h.limits.Used(ctx, h.tx, h.workspaceID, h.kind)
	if err != nil {
		return err
	}
	if now > h.limit.Max {
		return exceeded(h.kind, *h.limit, h.before)
	}
	return nil
}

// CheckRoom returns the same problem when nothing more fits. It holds no lock: it saves people from
// sending something large in vain, and Check still has to follow.
func (l *Limits) CheckRoom(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, kind Kind) error {
	if l == nil || l.source == nil {
		return nil
	}
	limit, err := l.source.Limit(ctx, tx, workspaceID, kind)
	if err != nil || limit == nil {
		return err
	}
	used, err := l.Used(ctx, tx, workspaceID, kind)
	if err != nil {
		return err
	}
	if used >= limit.Max {
		return exceeded(kind, *limit, used)
	}
	return nil
}

// Add changes the sum of a kind that is not counted, and holds its lock.
func Add(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID, kind Kind, amount int64) error {
	// The first row of a workspace is inserted with what it has. A sum never falls below zero.
	_, err := tx.Exec(ctx, `INSERT INTO workspace_usage AS u (workspace_id, kind, amount) VALUES ($1, $2, greatest($3::bigint, 0))
		ON CONFLICT (workspace_id, kind) DO UPDATE SET amount = greatest(u.amount + $3::bigint, 0)`, workspaceID, kind, amount)
	return err
}

func stored(ctx context.Context, tx pgx.Tx, workspaceID uuid.UUID) (amount int64, err error) {
	err = tx.QueryRow(ctx, "SELECT COALESCE(sum(amount), 0)::bigint FROM workspace_usage WHERE workspace_id = $1 AND kind = $2", workspaceID, Storage).Scan(&amount)
	return amount, err
}

// CodeLimit is the code of the problem.
const CodeLimit = "plan_limit"

var details = map[Kind]string{
	Seats:    "The %s plan has no room for more people. Everyone who is here can work on as before. An owner can choose another plan, or free a seat.",
	Projects: "The %s plan has no room for more projects. All projects that are here work on as before. An owner can choose another plan, or archive a project.",
	Storage:  "The %s plan has no room for this file. All files that are here stay, and can be opened and deleted. An owner can choose another plan.",
}

func exceeded(kind Kind, limit Limit, used int64) *httpapi.Problem {
	p := httpapi.NewProblem(http.StatusForbidden, CodeLimit, fmt.Sprintf(details[kind], limit.Plan))
	p.Limit = &httpapi.PlanLimit{Kind: string(kind), Plan: limit.Plan, Max: limit.Max, Used: used}
	return p
}
