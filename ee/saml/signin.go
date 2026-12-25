package saml

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/crewjam/saml"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/ee/saml/store"
	"github.com/Moccilabs/pacetion/internal/identity"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

const maxTarget = 1000 // characters

var errOff = httpapi.NewProblem(http.StatusConflict, "saml_off", "Signing in with SSO is turned off. Use your password.")

// started is a sign-in on its way to the identity provider.
type started struct {
	URL string // where the browser goes
	// Browser is a secret that the browser keeps. An answer only counts together with it: nobody
	// can slip a sign-in of their own to somebody else.
	Browser string
}

// start begins a sign-in. browser is the secret that the browser has already, or empty.
func (s *Service) start(ctx context.Context, browser, target string) (started, error) {
	var connection store.SamlConnection
	offered := false
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := q.GetSettings(ctx)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && (!row.Enabled || row.LiveID == nil) {
			return nil
		}
		if err != nil {
			return err
		}
		offered = true
		connection, err = q.GetConnection(ctx, *row.LiveID)
		return err
	})
	if err != nil {
		return started{}, err
	}
	if !offered || !s.isHTTPS() {
		return started{}, errOff
	}
	return s.request(ctx, connection, browser, target, nil)
}

// startTest begins a sign-in with the settings that were saved last. It signs nobody in.
func (s *Service) startTest(ctx context.Context, userID uuid.UUID, version int32, browser, target string) (started, error) {
	if !s.isHTTPS() {
		return started{}, errNeedsHTTPS
	}
	var connection store.SamlConnection
	if err := s.change(ctx, version, func(_ pgx.Tx, _ *store.Queries, now settings) error {
		if now.Version == 0 {
			return errNothingSaved
		}
		connection = now.Saved
		return nil
	}); err != nil {
		return started{}, err
	}
	return s.request(ctx, connection, browser, target, &userID)
}

func (s *Service) request(ctx context.Context, connection store.SamlConnection, browser, target string, testedBy *uuid.UUID) (started, error) {
	provider, err := parseMetadata([]byte(connection.Metadata), connection.FetchedAt)
	if err != nil {
		return started{}, err
	}
	acs, err := url.Parse(s.acs())
	if err != nil {
		return started{}, err
	}
	sp := saml.ServiceProvider{EntityID: s.entityID(), AcsURL: *acs, AuthnNameIDFormat: saml.PersistentNameIDFormat}
	if connection.IDAttribute != "" {
		sp.AuthnNameIDFormat = saml.UnspecifiedNameIDFormat
	}
	request, err := sp.MakeAuthenticationRequest(provider.SignInURL, saml.HTTPRedirectBinding, saml.HTTPPostBinding)
	if err != nil {
		return started{}, err
	}
	// The identity provider hands RelayState back. It only helps to find the request again; what
	// counts is the ID inside the signed assertion.
	address, err := request.Redirect(request.ID, &sp)
	if err != nil {
		return started{}, err
	}
	if len(browser) != base64.RawURLEncoding.EncodedLen(32) {
		secret := make([]byte, 32)
		rand.Read(secret) // never fails: crypto/rand aborts the program instead
		browser = base64.RawURLEncoding.EncodeToString(secret)
	}
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		return store.New(tx).CreateRequest(ctx, store.CreateRequestParams{
			ID: request.ID, BrowserHash: hash(browser), ConnectionID: connection.ID, TestedBy: testedBy,
			Target: localPath(target), Lifetime: requestLifetime,
		})
	})
	return started{URL: address.String(), Browser: browser}, err
}

// hash needs no salt: secrets are random, and nothing else that it gets is one.
func hash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// localPath returns the target if it is a page of Pacetion, and the start page otherwise. The
// address of an invite is a secret, which is not stored: the browser remembers that on its own.
func localPath(target string) string {
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || len(target) > maxTarget ||
		!strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") || httpapi.HideToken(u.Path) != u.Path ||
		strings.ContainsFunc(target, func(r rune) bool { return r == '\\' || unicode.IsControl(r) }) {
		return "/"
	}
	return target
}

// received is an answer that a browser brought.
type received struct {
	Response, RelayState string
	Browser, UserAgent   string
}

// Reasons in the address of the page that says that somebody could not sign in. The page has its
// own words for them, without technical details.
const (
	reasonDenied   = "denied"    // by the identity provider
	reasonRefused  = "refused"   // the answer cannot be used
	reasonExpired  = "expired"   // it took too long, or the browser did not ask
	reasonNoInvite = "no_invite" // neither an account nor an invite
	reasonNoEmail  = "no_email"  // the same, because there was no address
	reasonTaken    = "taken"     // the account belongs to another identity
)

// landing is where a browser goes after an answer.
type landing struct {
	Target string // a path
	// Session is set when somebody is signed in, and ConnectToken when a password is still needed.
	Session      *identity.NewSession
	ConnectToken string
}

const (
	refusedPage = "/sign-in/sso/refused"
	connectPage = "/sign-in/sso/connect"
)

// page adds values behind the #, where they get into no log.
func page(path string, values url.Values) string { return path + "#" + values.Encode() }

func refusedLanding(reason, email string) landing {
	values := url.Values{"reason": {reason}}
	if email != "" {
		values.Set("email", email)
	}
	return landing{Target: page(refusedPage, values)}
}

// receive checks an answer and signs the person in, or keeps the result of a test.
func (s *Service) receive(ctx context.Context, accounts *identity.Service, in received) (landing, error) {
	now := time.Now()
	var request store.TakeRequestRow
	var connection store.SamlConnection
	live := false
	err := s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		var err error
		if request, err = q.TakeRequest(ctx, store.TakeRequestParams{ID: in.RelayState, BrowserHash: hash(in.Browser)}); err != nil {
			return err
		}
		if connection, err = q.GetConnection(ctx, request.ConnectionID); err != nil {
			return err
		}
		row, err := q.GetSettings(ctx)
		live = row.Enabled && row.LiveID != nil && *row.LiveID == connection.ID
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		logRefusal(ctx, "unknown_request", false)
		return refusedLanding(reasonExpired, ""), nil
	}
	if err != nil {
		return landing{}, err
	}
	isTest := request.TestedBy != nil
	if !isTest && !live {
		logRefusal(ctx, "turned_off", false)
		return refusedLanding(reasonExpired, ""), nil
	}

	who, err := s.check(ctx, connection, in, now)
	var no *refusal
	if err != nil && !errors.As(err, &no) {
		return landing{}, err
	}
	if no != nil {
		logRefusal(ctx, no.Code, isTest)
	}
	if isTest {
		if no == nil && who.Email == "" {
			no = refuse("no_email", "The answer has no email address, which Pacetion needs the first time somebody signs in. Add an attribute with the name email at your identity provider, then test again.")
		}
		return landing{Target: request.Target}, s.finishTest(ctx, connection.ID, who, no)
	}
	if no != nil {
		if no.Code == codeDenied {
			return refusedLanding(reasonDenied, ""), nil
		}
		return refusedLanding(reasonRefused, ""), nil
	}
	return s.signIn(ctx, accounts, connection, request.Target, who, in.UserAgent)
}

func logRefusal(ctx context.Context, code string, isTest bool) {
	slog.WarnContext(ctx, "refused a SAML answer", "reason", code, "test", isTest)
}

// check reads the answer, and makes sure that nobody has used it before. The error is a refusal if
// the answer is to blame.
func (s *Service) check(ctx context.Context, connection store.SamlConnection, in received, now time.Time) (who person, err error) {
	provider, err := parseMetadata([]byte(connection.Metadata), connection.FetchedAt)
	if err != nil {
		return person{}, err
	}
	who, err = checkAnswer(in.Response, expected{
		Provider: provider, RequestID: in.RelayState, EntityID: s.entityID(), ACS: s.acs(), IDAttribute: connection.IDAttribute, Now: now,
	})
	if err != nil {
		return who, err
	}
	var added int64
	err = s.db.InGlobal(ctx, func(tx pgx.Tx) (err error) {
		added, err = store.New(tx).UseAssertion(ctx, store.UseAssertionParams{Hash: assertionHash(provider.EntityID, who.AssertionID), ExpiresAt: who.Expires})
		return err
	})
	if err == nil && added == 0 {
		return person{}, refuse("used_twice", "This answer was used before.")
	}
	return who, err
}

func (s *Service) finishTest(ctx context.Context, connectionID uuid.UUID, who person, no *refusal) error {
	result := store.SetTestResultParams{ID: connectionID, Passed: no == nil, Subject: shorten(who.Subject), Email: shorten(who.Email), Name: shorten(who.Name)}
	if no != nil {
		result.Problem, result.Text = no.Code, no.Text
	}
	return s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockSettings(ctx); err != nil {
			return err
		}
		if err := q.SetTestResult(ctx, result); err != nil {
			return err
		}
		if no != nil {
			return nil
		}
		if err := q.UseTestedConnection(ctx, connectionID); err != nil {
			return err
		}
		return q.DeleteUnusedConnections(ctx)
	})
}

// identityScope names the list that the IDs of people come from. The same ID can belong to somebody
// else in another attribute, so each attribute has a list of its own. The hash keeps it short.
func identityScope(connection store.SamlConnection) string {
	if connection.IDAttribute == "" {
		return connection.EntityID
	}
	return "attribute:" + hex.EncodeToString(hash(connection.EntityID+"\x00"+connection.IDAttribute))
}

func (s *Service) signIn(ctx context.Context, accounts *identity.Service, connection store.SamlConnection, target string, who person, userAgent string) (landing, error) {
	var hours int32
	if err := s.db.InGlobal(ctx, func(tx pgx.Tx) error {
		row, err := store.New(tx).GetSettings(ctx)
		hours = row.SessionHours
		return err
	}); err != nil {
		return landing{}, err
	}
	result, err := accounts.SignIn(ctx, identity.Proof{
		Issuer: identityScope(connection), Subject: who.Subject, Email: who.Email, Name: who.Name,
		Lifetime: time.Duration(hours) * time.Hour, Target: target, UserAgent: userAgent,
	})
	for refused, reason := range map[error]string{
		identity.ErrNoInvite: reasonNoInvite, identity.ErrNoEmail: reasonNoEmail, identity.ErrAccountTaken: reasonTaken,
	} {
		if errors.Is(err, refused) {
			slog.InfoContext(ctx, "refused a sign-in with SAML", "reason", reason)
			return refusedLanding(reason, who.Email), nil
		}
	}
	switch {
	case err != nil:
		return landing{}, err
	case result.ConnectToken != "":
		return landing{Target: page(connectPage, url.Values{"email": {who.Email}}), ConnectToken: result.ConnectToken}, nil
	case result.Created:
		target = "/" // it may have been the page of the invite, which is used up now
	}
	return landing{Target: target, Session: &result.Session}, nil
}
