package saml

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/ee/saml/store"
	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/identity"
	"github.com/Moccilabs/pacetion/internal/platform/event"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/outbound"
)

// defaultHours is what an admin sees before saving anything. No session with SAML is longer.
const defaultHours = 12

// settings is all that an admin sees.
type settings struct {
	License  entitlement.State
	Version  int32 // 0 as long as nobody has saved anything
	Hours    int32
	Saved    store.SamlConnection // empty before that
	Live     *uuid.UUID           // the connection that people sign in with
	Enabled  bool
	Required bool
	People   int // who are connected to an identity
}

var (
	errVersionConflict = httpapi.NewProblem(http.StatusConflict, "version_conflict",
		"Someone else changed these settings in the meantime. Check them, then try again.")
	errNeedsHTTPS = httpapi.NewProblem(http.StatusConflict, "saml_needs_https",
		"SAML only works when people open Pacetion with https.")
	errNeedsTest = httpapi.NewProblem(http.StatusConflict, "saml_test_required",
		"Test the connection before turning it on.")
	errNothingSaved = httpapi.NewProblem(http.StatusConflict, "saml_test_required",
		"Save the details of your identity provider first.")
)

// read returns what is stored.
func (s *Service) read(ctx context.Context, tx pgx.Tx) (settings, error) {
	now := settings{Hours: defaultHours}
	q := store.New(tx)
	row, err := q.GetSettings(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return now, nil
	}
	if err != nil {
		return now, err
	}
	now.Version, now.Hours, now.Live, now.Enabled = row.Version, row.SessionHours, row.LiveID, row.Enabled
	if now.Saved, err = q.GetConnection(ctx, row.SavedID); err != nil {
		return now, err
	}
	if now.Required, err = s.rule.Required(ctx, tx); err != nil {
		return now, err
	}
	now.People, err = identity.Directory{}.CountConnected(ctx, tx, s.Name())
	return now, err
}

// settings returns what is stored, together with the state of the license.
func (s *Service) settings(ctx context.Context) (now settings, err error) {
	state, err := s.paid.State(ctx, uuid.Nil, entitlement.SAML)
	if err != nil {
		return now, err
	}
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		now, err = s.read(ctx, tx)
		return err
	})
	now.License = state
	return now, err
}

// change runs fn with the present settings, which stay as they are until it is done. version is
// the one that the admin saw.
func (s *Service) change(ctx context.Context, version int32, fn func(tx pgx.Tx, q *store.Queries, now settings) error) error {
	var outdated *settings
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockSettings(ctx); err != nil {
			return err
		}
		now, err := s.read(ctx, tx)
		if err != nil {
			return err
		}
		if now.Version != version {
			outdated = &now
			return errVersionConflict
		}
		return fn(tx, q, now)
	})
	if outdated != nil {
		if outdated.License, err = s.paid.State(ctx, uuid.Nil, entitlement.SAML); err != nil {
			return err
		}
		conflict := *errVersionConflict
		conflict.Current = s.toBody(*outdated)
		return &conflict
	}
	return err
}

// newSettings is what an admin entered about the identity provider.
type newSettings struct {
	Version int32
	// One of the two is empty.
	MetadataURL, MetadataXML string
	IDAttribute              string
	Hours                    int32
}

// save checks the metadata and stores the settings. A new identity provider only takes the place
// of the present one when it has passed a test.
func (s *Service) save(ctx context.Context, userID uuid.UUID, in newSettings) error {
	in.MetadataURL, in.MetadataXML, in.IDAttribute = strings.TrimSpace(in.MetadataURL), strings.TrimSpace(in.MetadataXML), strings.TrimSpace(in.IDAttribute)
	if (in.MetadataURL == "") == (in.MetadataXML == "") {
		message := "Enter the metadata URL, or paste the XML."
		if in.MetadataURL != "" {
			message = "Use the URL or the XML, not both."
		}
		return invalid("body.metadata_url", message)
	}
	// Whoever has seen old settings learns that first, and not what a server answers.
	if err := s.change(ctx, in.Version, func(pgx.Tx, *store.Queries, settings) error { return nil }); err != nil {
		return err
	}
	field, metadata := "body.metadata_xml", []byte(in.MetadataXML)
	if in.MetadataURL != "" {
		field = "body.metadata_url"
		var err error
		if metadata, err = s.web.Get(ctx, in.MetadataURL, maxMetadata); err != nil {
			slog.WarnContext(ctx, "cannot load SAML metadata", "error", err)
			return invalid(field, loadProblem(err))
		}
	}
	provider, err := parseMetadata(metadata, time.Now())
	if err != nil {
		return invalid(field, err.Error())
	}
	return s.change(ctx, in.Version, func(tx pgx.Tx, q *store.Queries, now settings) error {
		changes := map[string]event.Change{}
		saved, isNew := now.Saved.ID, true
		if now.Version > 0 {
			// Without an error: what is stored was read by the same function, maybe years ago.
			old, err := parseMetadata([]byte(now.Saved.Metadata), now.Saved.FetchedAt)
			sameProvider := err == nil && old.same(provider)
			isNew = !sameProvider || now.Saved.MetadataUrl != in.MetadataURL || now.Saved.IDAttribute != in.IDAttribute
			if !sameProvider {
				changes["metadata"] = event.Change{}
			}
		} else {
			changes["metadata"] = event.Change{}
		}
		if now.Saved.MetadataUrl != in.MetadataURL {
			changes["metadata_url"] = event.Change{}
		}
		if now.Saved.IDAttribute != in.IDAttribute {
			changes["id_attribute"] = event.Change{}
		}
		if now.Version == 0 {
			changes["session_hours"] = event.Change{New: in.Hours}
		} else if now.Hours != in.Hours {
			changes["session_hours"] = event.Change{Old: now.Hours, New: in.Hours}
		}
		if !isNew {
			if err := q.SetMetadata(ctx, store.SetMetadataParams{ID: saved, Metadata: string(metadata)}); err != nil {
				return err
			}
		}
		if len(changes) == 0 {
			return nil
		}
		if isNew {
			var err error
			if saved, err = uuid.NewV7(); err != nil {
				return err
			}
			if err := q.CreateConnection(ctx, store.CreateConnectionParams{
				ID: saved, MetadataUrl: in.MetadataURL, Metadata: string(metadata), EntityID: provider.EntityID, IDAttribute: in.IDAttribute,
			}); err != nil {
				return err
			}
		}
		if err := q.SaveSettings(ctx, store.SaveSettingsParams{SessionHours: in.Hours, SavedID: saved}); err != nil {
			return err
		}
		if err := q.DeleteUnusedConnections(ctx); err != nil {
			return err
		}
		return event.RecordChanges(ctx, tx, event.SAMLSettingsChanged, userID, changes)
	})
}

func invalid(location, message string) error {
	return huma.Error422UnprocessableEntity("Check the highlighted fields.", &huma.ErrorDetail{Location: location, Message: message})
}

func loadProblem(err error) string {
	switch {
	case errors.Is(err, outbound.ErrNotHTTPS):
		return "Enter an address that starts with https:// and leads only to such addresses."
	case errors.Is(err, outbound.ErrPrivate):
		return "This address is in a private network. The person who manages this server can allow it with PACETION_ALLOWED_PRIVATE_ADDRESSES, or you can paste the XML."
	case errors.Is(err, outbound.ErrTooLarge):
		return "The document at this address is larger than 1 MB."
	}
	return "Pacetion could not load this address. Check it, or paste the XML."
}

// switches is what an admin turns on and off.
type switches struct {
	Version           int32
	Enabled, Required bool
}

// setSwitches turns the sign-in on or off, for those who want it or for everyone. Turning off is
// always possible, also without a license.
func (s *Service) setSwitches(ctx context.Context, userID uuid.UUID, in switches) error {
	if in.Required && !in.Enabled {
		return invalid("body.required", "Show “Continue with SSO” on the sign-in page first.")
	}
	licensed := s.paid.RequireActive(ctx, uuid.Nil, entitlement.SAML)
	return s.change(ctx, in.Version, func(tx pgx.Tx, q *store.Queries, now settings) error {
		if in.Enabled == now.Enabled && in.Required == now.Required {
			return nil
		}
		if in.Enabled && !now.Enabled || in.Required && !now.Required {
			switch {
			case licensed != nil:
				return licensed
			case !s.isHTTPS():
				return errNeedsHTTPS
			case now.Version == 0:
				return errNothingSaved
			case !now.Saved.TestPassed || now.Live == nil || *now.Live != now.Saved.ID:
				return errNeedsTest
			}
		}
		changes := map[string]event.Change{}
		if in.Enabled != now.Enabled {
			changes["enabled"] = event.Change{Old: now.Enabled, New: in.Enabled}
		}
		if err := q.SetEnabled(ctx, in.Enabled); err != nil {
			return err
		}
		if in.Required != now.Required {
			changes["required"] = event.Change{Old: now.Required, New: in.Required}
			if err := s.rule.Set(ctx, tx, in.Required); err != nil {
				return err
			}
		}
		return event.RecordChanges(ctx, tx, event.SAMLSettingsChanged, userID, changes)
	})
}
