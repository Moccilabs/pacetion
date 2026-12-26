// Package demo runs a public demo of Pacetion: whoever opens it gets a workspace of their own, with
// examples in it, that is deleted a day later.
//
// A visitor is a normal member of a normal workspace, so everything about access holds for them as for
// anyone else. This package only opens and deletes demos, and refuses the operations that make no
// sense for somebody without an account (operations.go). It is only used in demo mode.
package demo

import (
	"context"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/demo/store"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/config"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
	"github.com/Moccilabs/pacetion/internal/platform/timezone"
)

const (
	// lifetime is how long a demo exists.
	lifetime = 24 * time.Hour
	// addressWindow is the time in which demos from one address are counted.
	addressWindow = time.Hour
	// preparation is how long a demo may take until its visitor is in it, and reserved how long its
	// place is kept meanwhile. After that it is deleted, whatever happened to its process.
	preparation = time.Minute
	reserved    = 5 * time.Minute
	// endTimeout is how long it may take to give up a demo that nobody will use.
	endTimeout = 10 * time.Second
	// maxPreparing limits how many demos this process prepares at once. The others wait for their
	// turn, so that a crowd leaves connections to the database for everyone else.
	maxPreparing = 4

	// Domain has the addresses of all accounts of demos. No email ever leads there (RFC 2606).
	Domain = "demo.invalid"
)

// Accounts is what this module needs to know about accounts. Every method runs inside the
// transaction of the caller.
type Accounts interface {
	AddAccounts(ctx context.Context, tx pgx.Tx, people []Person) error
	RemoveAccounts(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) error
	// HasAccountsOutside reports whether there is an account whose address is not below the domain.
	HasAccountsOutside(ctx context.Context, tx pgx.Tx, domain string) (bool, error)
	// StartSession signs an account in and returns the token for the cookie.
	StartSession(ctx context.Context, tx pgx.Tx, userID uuid.UUID, userAgent string, lifetime time.Duration) (token string, err error)
}

// Workspaces is what this module needs to know about workspaces. Every method runs inside the
// transaction of the caller, which is inside the workspace.
type Workspaces interface {
	AddDemo(ctx context.Context, tx pgx.Tx, w Workspace) error
	// PurgeDemo deletes the workspace of a demo with everything in it, and no other one.
	PurgeDemo(ctx context.Context, tx pgx.Tx, id uuid.UUID) error
}

// Person is an account of a demo.
type Person struct {
	ID                 uuid.UUID
	Name, Email, Title string
	Role               authz.Role
}

// Workspace is the workspace of a demo.
type Workspace struct {
	ID                   uuid.UUID
	Name, Slug, Timezone string
	People               []Person // exactly one of them is the owner
}

// Modules are the parts of the program that a demo consists of.
type Modules struct {
	Accounts   Accounts
	Workspaces Workspaces
	Projects   Projects
	Cycles     Cycles
	Items      Items
}

// Service opens and deletes demos.
type Service struct {
	db         *tenancy.DB
	cfg        config.Demo
	modules    Modules
	addressKey []byte
	patience   time.Duration // preparation, and less in tests
	preparing  chan struct{}
	log        *slog.Logger
	// warned is set once the log says that the address of a proxy counts as that of the visitors.
	warned atomic.Bool
}

// New returns the service. secret is the secret of the installation.
func New(db *tenancy.DB, cfg config.Demo, secret string, modules Modules, log *slog.Logger) (*Service, error) {
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, "pacetion demo addresses v1", sha256.Size)
	if err != nil {
		return nil, fmt.Errorf("derive the key for addresses: %w", err)
	}
	return &Service{db: db, cfg: cfg, modules: modules, addressKey: key, patience: preparation, preparing: make(chan struct{}, maxPreparing), log: log}, nil
}

// CheckInstallation returns an error when somebody uses this installation for their work: a demo is
// open to the whole internet, and deletes what is in it.
func (s *Service) CheckInstallation(ctx context.Context) error {
	var used bool
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		used, err = s.modules.Accounts.HasAccountsOutside(ctx, tx, Domain)
		return err
	})
	if err != nil {
		return fmt.Errorf("look for accounts: %w", err)
	}
	if used {
		return errors.New("PACETION_DEMO is on, but this installation already has real accounts: a public demo needs a database of its own")
	}
	return nil
}

// Demo is the demo of one visitor.
type Demo struct {
	ExpiresAt time.Time
	// Slug and Project say where the board of the visitor is.
	Slug, Project string
	// Token is their session. Only a demo that was just opened has it.
	Token string
}

// OfVisitor returns the demo of an account, and ok=false when it has ended.
func (s *Service) OfVisitor(ctx context.Context, userID uuid.UUID) (d Demo, ok bool, err error) {
	var row store.GetDemoOfVisitorRow
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		row, err = store.New(tx).GetDemoOfVisitor(ctx, userID)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Demo{}, false, nil
	}
	// A visitor cannot change the identifier of an example.
	return Demo{ExpiresAt: row.ExpiresAt, Slug: row.Slug, Project: examples[0].identifier}, err == nil, err
}

// Visitor is somebody who wants to try Pacetion.
type Visitor struct {
	Address   netip.Addr
	UserAgent string
	Timezone  string // an IANA name, or anything else for UTC
}

// Open makes a demo for a visitor, or returns a 429 or a 503 that says when to try again. The context
// is that of the request: it ends when the visitor does not wait.
func (s *Service) Open(request context.Context, v Visitor) (Demo, error) {
	ctx, cancel := context.WithTimeout(request, s.patience)
	defer cancel()
	if !timezone.Valid(v.Timezone) {
		v.Timezone = timezone.UTC
	}
	plan, err := newPlan(v.Timezone)
	if err != nil {
		return Demo{}, err
	}
	var opened Demo
	if err = s.reserve(ctx, plan, s.hash(v.Address)); err == nil {
		if opened, err = s.prepare(ctx, plan, v.UserAgent); err == nil {
			return opened, nil
		}
		// Whoever does not wait has had their attempt. A failure of the server is not theirs.
		s.end(request, plan.workspace.ID, request.Err() != nil)
		err = fmt.Errorf("prepare a demo: %w", err)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) && request.Err() == nil {
		s.log.WarnContext(ctx, "a demo was not ready in time", "error", err)
		return Demo{}, tryAgain(http.StatusServiceUnavailable, "demos_full", busy, int(time.Minute.Seconds()))
	}
	return Demo{}, err
}

// end gives up a demo that nobody will use. The job deletes what there is of it, like any other that is
// over, so that this takes no longer than the request itself. counts says whether it goes on counting
// for the address.
func (s *Service) end(ctx context.Context, id uuid.UUID, counts bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), endTimeout)
	defer cancel()
	if err := s.db.InGlobal(ctx, func(tx pgx.Tx) error { return store.New(tx).EndDemo(ctx, store.EndDemoParams{ID: id, Counts: counts}) }); err != nil {
		s.log.ErrorContext(ctx, "a demo that failed keeps its place until it expires", "workspace_id", id, "error", err)
	}
}

// busy is why there is no demo for anybody right now.
const busy = "Many people are trying Pacetion right now."

// reserve takes one of the places before anything is created.
func (s *Service) reserve(ctx context.Context, p *plan, addressHash []byte) error {
	return s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockDemos(ctx); err != nil {
			return err
		}
		if err := q.ForgetAddresses(ctx, addressWindow); err != nil {
			return err
		}
		seconds, err := q.AddressRetryAfter(ctx, store.AddressRetryAfterParams{AddressHash: addressHash, TimeWindow: addressWindow, MaxDemos: int32(s.cfg.PerAddress)})
		if err != nil {
			return err
		}
		if seconds > 0 {
			return tryAgain(http.StatusTooManyRequests, "too_many_demos", "Many people are trying Pacetion from your network.", int(seconds))
		}
		if seconds, err = q.SpaceRetryAfter(ctx, int32(s.cfg.MaxActive)); err != nil {
			return err
		}
		if seconds > 0 {
			return tryAgain(http.StatusServiceUnavailable, "demos_full", busy, int(seconds))
		}
		return q.ReserveDemo(ctx, store.ReserveDemoParams{ID: p.workspace.ID, Slug: p.workspace.Slug, VisitorID: p.visitor.ID, People: p.ids(), AddressHash: addressHash, Lifetime: reserved})
	})
}

func tryAgain(status int, code, why string, seconds int) error {
	problem := httpapi.NewProblem(status, code, fmt.Sprintf("%s Try again in %s, or install it on your own server.", why, duration(seconds)))
	return huma.ErrorWithHeaders(problem, http.Header{"Retry-After": {strconv.Itoa(seconds)}})
}

// duration writes a time for people, rounded up.
func duration(seconds int) string {
	count, unit := (seconds+59)/60, "minute"
	if count >= 60 {
		count, unit = (seconds+3599)/3600, "hour"
	}
	if count != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", count, unit)
}

// prepare creates everything of a demo and signs the visitor in.
func (s *Service) prepare(ctx context.Context, p *plan, userAgent string) (d Demo, err error) {
	select {
	case s.preparing <- struct{}{}:
		defer func() { <-s.preparing }()
	case <-ctx.Done():
		return d, ctx.Err()
	}
	quiet := event.Quietly(ctx)
	if err := s.db.InWorkspace(quiet, p.workspace.ID, func(tx pgx.Tx) error {
		if _, err := store.New(tx).HoldDemo(quiet, p.workspace.ID); err != nil {
			return fmt.Errorf("hold the place: %w", err)
		}
		if err := s.modules.Accounts.AddAccounts(quiet, tx, p.workspace.People); err != nil {
			return err
		}
		return s.modules.Workspaces.AddDemo(quiet, tx, p.workspace)
	}); err != nil {
		return d, err
	}
	if d.Project, err = s.fill(ctx, p); err != nil {
		return d, fmt.Errorf("create the examples: %w", err)
	}
	d.Slug = p.workspace.Slug
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		if d.ExpiresAt, err = store.New(tx).StartDemo(ctx, store.StartDemoParams{ID: p.workspace.ID, Lifetime: lifetime}); err != nil {
			return err
		}
		// The same moment ends both, because now() is the start of the transaction.
		d.Token, err = s.modules.Accounts.StartSession(ctx, tx, p.visitor.ID, userAgent, lifetime)
		return err
	})
	return d, err
}

// remove deletes a demo with its workspace, accounts and sessions, and its files soon after. Only its
// row stays for as long as it counts for an address.
func (s *Service) remove(ctx context.Context, id uuid.UUID) error {
	return s.db.InWorkspace(ctx, id, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := q.LockDemo(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.modules.Workspaces.PurgeDemo(ctx, tx, id); err != nil {
			return err
		}
		if err := s.modules.Accounts.RemoveAccounts(ctx, tx, row.People); err != nil {
			return err
		}
		if err := event.AnnounceSessionEnded(ctx, tx, row.VisitorID); err != nil {
			return err
		}
		if row.Counts {
			return q.EmptyDemo(ctx, id)
		}
		return q.DeleteDemo(ctx, id)
	})
}

// hash stands for an address without telling it. Whoever has a whole network of IPv6 counts once.
func (s *Service) hash(address netip.Addr) []byte {
	address = address.Unmap().WithZone("")
	bits := address.BitLen()
	if address.Is6() {
		bits = 64
	}
	network, err := address.Prefix(bits)
	if err != nil {
		network = netip.Prefix{} // no address at all: everyone like this counts together
	}
	mac := hmac.New(sha256.New, s.addressKey)
	mac.Write([]byte(network.String()))
	return mac.Sum(nil)
}

// newSuffix returns what makes the slug of a demo different from all others.
func newSuffix() string {
	random := make([]byte, 10)
	rand.Read(random) // never fails: crypto/rand aborts the program instead
	return strings.ToLower(base32.StdEncoding.EncodeToString(random))
}
