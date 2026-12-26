package notify

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/notify/store"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/signedid"
)

const (
	unsubscribePath    = "/unsubscribe/"
	unsubscribePurpose = "notify.unsubscribe:"
)

var errUnsubscribeInvalid = httpapi.NewProblem(http.StatusBadRequest, "unsubscribe_invalid", "This link doesn't work. Open the one in the email again, or change what you get in the settings.")

// Links makes the addresses in emails.
type Links struct {
	signer *signedid.Signer
	base   *url.URL
}

// NewLinks returns the links of an installation. base may be nil where nothing sends email.
func NewLinks(signer *signedid.Signer, base *url.URL) *Links { return &Links{signer, base} }

func (l *Links) inbox(slug string) string { return l.base.JoinPath(slug, "inbox").String() }

func (l *Links) settings(slug string) string {
	return l.base.JoinPath(slug, "settings", "notifications").String()
}

// about leads to what a notification is about: to the inbox if it is there.
func (l *Links) about(slug string, u Unread) string {
	if !u.InApp {
		return l.subject(slug, u)
	}
	return l.inbox(slug) + "?notification=" + u.ID.String()
}

// subject leads to the work item or the page itself, or to the cycles of the project.
func (l *Links) subject(slug string, u Unread) string {
	if u.Kind == cycleEnds {
		return l.base.JoinPath(slug, "projects", u.Project, "cycles").String()
	}
	if u.PageID != nil {
		return l.base.JoinPath(slug, "pages", u.PageID.String()).String()
	}
	return l.base.JoinPath(slug, "work-items", u.Code).String()
}

// unsubscribe turns emails about these kinds off, for whoever has the link. It does not expire.
func (l *Links) unsubscribe(target unsubscribeTarget) string {
	return l.base.JoinPath(unsubscribePath, l.token(target)).String()
}

// unsubscribeTarget is what a link to stop emails names. The signature covers all of it.
type unsubscribeTarget struct {
	WorkspaceID, UserID uuid.UUID
	Kinds               []string
}

// token returns "mention.<signed IDs>", or with several kinds "mention,due_date.<signed IDs>".
func (l *Links) token(target unsubscribeTarget) string {
	names := strings.Join(target.Kinds, ",")
	return names + "." + l.signer.Token(unsubscribePurpose+names, target.WorkspaceID, target.UserID)
}

func (l *Links) parse(token string) (target unsubscribeTarget, ok bool) {
	names, signed, _ := strings.Cut(token, ".")
	ids, ok := l.signer.Parse(unsubscribePurpose+names, signed, 2)
	if !ok {
		return unsubscribeTarget{}, false
	}
	return unsubscribeTarget{WorkspaceID: ids[0], UserID: ids[1], Kinds: strings.Split(names, ",")}, true
}

// subscriber is what the page to stop emails shows.
type subscriber struct {
	Email, WorkspaceName, WorkspaceSlug string
	Kinds                               []string
	InInbox                             bool // whether all of these kinds still arrive there
	Stopped                             bool // whether all of them are off, also for when email as a whole is on again
}

// lookUp says what a link would stop. It changes nothing, because mail scanners open links.
func (s *Service) lookUp(ctx context.Context, token string) (found subscriber, err error) {
	target, ok := s.Links.parse(token)
	if !ok {
		return subscriber{}, errUnsubscribeInvalid
	}
	err = s.db.InWorkspace(ctx, target.WorkspaceID, func(tx pgx.Tx) (err error) {
		found, err = s.subscriber(ctx, tx, target)
		return err
	})
	return found, err
}

// unsubscribe turns the emails off that a link names.
func (s *Service) unsubscribe(ctx context.Context, token string) (found subscriber, err error) {
	target, ok := s.Links.parse(token)
	if !ok {
		return subscriber{}, errUnsubscribeInvalid
	}
	err = s.db.InWorkspace(ctx, target.WorkspaceID, func(tx pgx.Tx) (err error) {
		// First of all, because a link of a workspace, an account or a membership that is gone fails here.
		if _, err := s.subscriber(ctx, tx, target); err != nil {
			return err
		}
		off := false
		var c settingsChange
		for _, kind := range target.Kinds {
			c.Kinds = append(c.Kinds, kindChange{Kind: kind, Email: &off})
		}
		if err := saveSettings(ctx, tx, target.WorkspaceID, target.UserID, c); err != nil {
			return err
		}
		found, err = s.subscriber(ctx, tx, target)
		return err
	})
	return found, err
}

func (s *Service) subscriber(ctx context.Context, tx pgx.Tx, target unsubscribeTarget) (subscriber, error) {
	name, slug, _, ok, err := s.Members.About(ctx, tx, target.WorkspaceID)
	if err != nil {
		return subscriber{}, err
	}
	email, _, err := s.Users.Contact(ctx, tx, target.UserID)
	if err != nil {
		return subscriber{}, err
	}
	roles, err := s.Members.Roles(ctx, tx, target.WorkspaceID, target.UserID)
	if err != nil {
		return subscriber{}, err
	}
	if _, member := roles[target.UserID]; !ok || !member || email == "" {
		return subscriber{}, errUnsubscribeInvalid
	}
	all, err := loadSettings(ctx, store.New(tx), target.WorkspaceID, target.UserID)
	if err != nil {
		return subscriber{}, err
	}
	its := all[target.UserID]
	return subscriber{
		Email: email, WorkspaceName: name, WorkspaceSlug: slug, Kinds: target.Kinds,
		InInbox: !slices.ContainsFunc(target.Kinds, func(kind string) bool { return !its.of(kind).InApp }),
		Stopped: !slices.ContainsFunc(target.Kinds, func(kind string) bool { return its.Kinds[kind].Email }),
	}, nil
}

// OneClick lets mail programs stop emails with a POST to the address of the page (RFC 8058), which
// they find in the header of the email. Everything else goes to next.
func (s *Service) OneClick(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.URL.Path, unsubscribePath)
		if !ok || r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		if _, err := s.unsubscribe(r.Context(), token); err != nil {
			var problem *httpapi.Problem
			if !errors.As(err, &problem) {
				slog.ErrorContext(r.Context(), "stop emails", "error", err)
				problem = httpapi.NewProblem(http.StatusInternalServerError, httpapi.CodeInternal, "Something went wrong on the server.")
			}
			problem.Write(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("These emails are off.\n"))
	})
}
