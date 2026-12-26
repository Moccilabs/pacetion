package license

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/ee/license/store"
	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

const (
	// maxAge is how long a process believes what it has read. It hears of most changes earlier,
	// through event.LicenseChanged.
	maxAge = time.Minute
	// reminderTime is how long before the end admins are reminded.
	reminderTime = 30 * 24 * time.Hour
)

// Service keeps the license of the installation.
type Service struct {
	db   *tenancy.DB
	keys PublicKeys

	mu     sync.Mutex
	cached *installed // nil when it has to be read
	reads  int        // counts Forget, so that a slow read does not bring back what is outdated
	clock  clock
}

// New returns the service, which accepts the keys that are signed with one of keys.
func New(db *tenancy.DB, keys PublicKeys) *Service { return &Service{db: db, keys: keys} }

// installed is the license of the installation at the time when it was read.
type installed struct {
	License
	valid    bool  // false without a key, and for one that this build does not accept
	version  int32 // 0 as long as nobody has saved a key
	key      string
	reminded bool

	databaseTime, latest time.Time // latest is zero before the first license
	readAt               time.Time // on the clock of this process, only to measure how long ago it was
}

// now is the time that counts for the license: the one of the database, unless the installation
// has already seen a later one.
func (i *installed) now() time.Time {
	now := i.databaseTime.Add(time.Since(i.readAt))
	if i.latest.After(now) {
		return i.latest
	}
	return now
}

func (i *installed) state() entitlement.State {
	switch {
	case !i.valid:
		return entitlement.None
	case i.ended(i.now()):
		return entitlement.Ended
	}
	return entitlement.Active
}

func (i *installed) featureState(f entitlement.Feature) entitlement.State {
	if !i.includes(f) {
		return entitlement.None
	}
	return i.state()
}

// endsSoon tells whether it is time for a reminder.
func (i *installed) endsSoon() bool {
	return i.state() == entitlement.Active && i.Ends.Sub(i.now()) <= reminderTime
}

// State implements entitlement.Source. The license is for all workspaces of the installation.
func (s *Service) State(ctx context.Context, _ uuid.UUID, feature entitlement.Feature) (entitlement.State, error) {
	i, err := s.current(ctx)
	if err != nil {
		return entitlement.None, err
	}
	return i.featureState(feature), nil
}

// Ended returns when the license ended, or nil if there is none or it is valid.
func (s *Service) Ended(ctx context.Context, _ uuid.UUID) (*time.Time, error) {
	i, err := s.current(ctx)
	if err != nil || i.state() != entitlement.Ended {
		return nil, err
	}
	at := i.Ends.UTC()
	return &at, nil
}

// HasLicense tells whether somebody has installed a key, whatever it is worth now.
func (s *Service) HasLicense(ctx context.Context) (bool, error) {
	i, err := s.current(ctx)
	return err == nil && i.key != "", err
}

// Forget makes the next question read the license again.
func (s *Service) Forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cached = nil
	s.reads++
}

func (s *Service) current(ctx context.Context) (*installed, error) {
	s.mu.Lock()
	cached, reads := s.cached, s.reads
	s.mu.Unlock()
	if cached != nil && time.Since(cached.readAt) < maxAge {
		return cached, nil
	}
	var i *installed
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		i, err = s.read(ctx, tx)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reads == reads {
		s.cached = i
	}
	return i, nil
}

func (s *Service) read(ctx context.Context, tx pgx.Tx) (*installed, error) {
	readAt := time.Now()
	row, err := store.New(tx).GetLicense(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the license: %w", err)
	}
	i := &installed{version: row.Version, key: row.Key, reminded: row.RemindedAt != nil, databaseTime: row.DatabaseTime, readAt: readAt}
	if row.LatestAt != nil {
		i.latest = *row.LatestAt
		s.clock.observe(i.latest)
	}
	if row.Key == "" {
		return i, nil
	}
	if i.License, _, err = parse(row.Key, s.keys); err != nil {
		slog.WarnContext(ctx, "the stored license key is not valid for this build, so paid features are off", "reason", err)
		return i, nil
	}
	i.valid = true
	return i, nil
}

var errVersionConflict = httpapi.NewProblem(http.StatusConflict, "version_conflict",
	"Someone else saved a license key in the meantime. Check the current license, then try again.")

// changesOf says what a new license changes. The key itself only counts as changed.
func changesOf(present *installed, license License) map[string]event.Change {
	validUntil, features := event.Change{New: license.Ends.UTC().Format(time.DateOnly)}, event.Change{New: license.Features}
	if present.valid {
		validUntil.Old, features.Old = present.Ends.UTC().Format(time.DateOnly), present.Features
	}
	return map[string]event.Change{"key": {}, "valid_until": validUntil, "features": features}
}

// newKey is what an admin pasted.
type newKey struct {
	Text        string
	Version     int32 // of the license that they saw
	AcceptOlder bool  // whether it may replace one that ends later
}

// install checks a key and makes it the license of the installation.
func (s *Service) install(ctx context.Context, userID uuid.UUID, in newKey) (*installed, error) {
	license, key, err := parse(in.Text, s.keys)
	if err != nil {
		return nil, err
	}
	var saved *installed
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockLicense(ctx); err != nil {
			return err
		}
		present, err := s.read(ctx, tx)
		if err != nil {
			return err
		}
		switch {
		case in.Version != present.version:
			conflict := *errVersionConflict
			conflict.Current = toBody(present)
			return &conflict
		case license.ended(present.now()):
			return httpapi.NewProblem(http.StatusUnprocessableEntity, "license_key_ended",
				fmt.Sprintf("This license ended on %s. Paste the key of a newer one.", FormatDate(license.Ends)))
		case key == present.key:
			saved = present
			return nil
		case present.valid && license.Ends.Before(present.Ends) && !in.AcceptOlder:
			return httpapi.NewProblem(http.StatusConflict, "license_key_older",
				fmt.Sprintf("This key ends on %s. The current license is valid until %s.", FormatDate(license.Ends), FormatDate(present.Ends)))
		}
		if err := q.SaveLicense(ctx, store.SaveLicenseParams{Key: key, InstalledBy: userID}); err != nil {
			return fmt.Errorf("save the license: %w", err)
		}
		if err := q.StartClock(ctx); err != nil {
			return fmt.Errorf("start the clock: %w", err)
		}
		if err := event.RecordChanges(ctx, tx, event.LicenseInstalled, userID, changesOf(present, license)); err != nil {
			return err
		}
		if err := event.AnnounceLicenseChanged(ctx, tx); err != nil {
			return err
		}
		saved, err = s.read(ctx, tx)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.Forget()
	return saved, nil
}
