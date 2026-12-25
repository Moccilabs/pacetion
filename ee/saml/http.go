package saml

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/identity"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

type settingsBody struct {
	License  string `json:"license" enum:"active,ended" doc:"ended: people can still sign in and SSO can be turned off, but nothing else can be changed."`
	Version  int32  `json:"version" doc:"Send it along with a change. 0 before the first one."`
	EntityID string `json:"entity_id" doc:"The name of this installation, for the identity provider."`
	ACSURL   string `json:"acs_url" doc:"The address that the identity provider sends its answers to."`
	HTTPS    bool   `json:"https" doc:"Whether people open Pacetion with https. SAML does not work without it."`

	MetadataURL  string `json:"metadata_url" doc:"Empty if the metadata was pasted."`
	MetadataXML  string `json:"metadata_xml" doc:"Empty if the metadata comes from an address."`
	IDAttribute  string `json:"id_attribute" doc:"The attribute that identifies a person, or empty for the NameID."`
	SessionHours int32  `json:"session_hours" doc:"How long a session lasts, used or not."`

	Test     testBody `json:"test"`
	Tested   bool     `json:"tested" doc:"Whether the settings can be turned on: the last test of exactly these passed."`
	Enabled  bool     `json:"enabled" doc:"Whether the sign-in page offers SSO."`
	Required bool     `json:"required" doc:"Whether everyone has to use SSO, except admins of the installation and owners of workspaces that existed when this was turned on."`
	People   int      `json:"people" doc:"How many accounts are connected to an identity."`
}

type testBody struct {
	State   string     `json:"state" enum:"none,passed,failed"`
	At      *time.Time `json:"at,omitempty"`
	Problem string     `json:"problem,omitempty" example:"wrong_audience" doc:"Why it failed, for programs. Clients show text for codes that they do not know."`
	Text    string     `json:"text,omitempty" doc:"Why it failed, for people."`
	ID      string     `json:"id,omitempty" doc:"What the identity provider sent, as far as it was signed."`
	Email   string     `json:"email,omitempty"`
	Name    string     `json:"name,omitempty"`
}

func (s *Service) toBody(now settings) settingsBody {
	b := settingsBody{
		License: string(now.License), Version: now.Version, EntityID: s.entityID(), ACSURL: s.acs(), HTTPS: s.isHTTPS(),
		MetadataURL: now.Saved.MetadataUrl, IDAttribute: now.Saved.IDAttribute, SessionHours: now.Hours,
		Test: testBody{State: "none"}, Enabled: now.Enabled, Required: now.Required, People: now.People,
		Tested: now.Saved.TestPassed && now.Live != nil && *now.Live == now.Saved.ID,
	}
	if b.MetadataURL == "" {
		b.MetadataXML = now.Saved.Metadata
	}
	if at := now.Saved.TestedAt; at != nil {
		utc := at.UTC()
		b.Test = testBody{
			State: "failed", At: &utc, Problem: now.Saved.TestProblem, Text: now.Saved.TestText,
			ID: now.Saved.TestSubject, Email: now.Saved.TestEmail, Name: now.Saved.TestName,
		}
		if now.Saved.TestPassed {
			b.Test.State = "passed"
		}
	}
	return b
}

type settingsOutput struct {
	Body settingsBody
}

type changeInput struct {
	Body changeBody
}

type changeBody struct {
	Version      int32  `json:"version" doc:"The version of the settings that the user saw. If they have changed since then, the answer is 409."`
	MetadataURL  string `json:"metadata_url,omitempty" maxLength:"2000" doc:"An https address. Send this or metadata_xml."`
	MetadataXML  string `json:"metadata_xml,omitempty" doc:"Up to 1 MB."`
	IDAttribute  string `json:"id_attribute,omitempty" maxLength:"300" doc:"An attribute with an ID that never moves to another person. Without it, the identity provider has to send a NameID in the format persistent."`
	SessionHours int32  `json:"session_hours" enum:"1,4,8,12"`
}

type switchesInput struct {
	Body switchesBody
}

type switchesBody struct {
	Version  int32 `json:"version" doc:"The version of the settings that the user saw."`
	Enabled  bool  `json:"enabled"`
	Required bool  `json:"required" doc:"Only together with enabled."`
}

type testInput struct {
	Browser string `cookie:"__Host-pacetion_saml" hidden:"true"`
	Body    testStartBody
}

type testStartBody struct {
	Version int32  `json:"version" doc:"The version of the settings that the user saw."`
	Target  string `json:"target" maxLength:"1000" example:"/acme/settings/saml" doc:"The page of Pacetion to open after the test."`
}

type startInput struct {
	Browser string `cookie:"__Host-pacetion_saml" hidden:"true"`
	Body    startBody
}

type startBody struct {
	Target string `json:"target,omitempty" maxLength:"1000" example:"/acme/work" doc:"The page of Pacetion to open after the sign-in."`
}

type startOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      startedBody
}

type startedBody struct {
	URL string `json:"url" doc:"The address at the identity provider to open now."`
}

type answerInput struct {
	Browser   string `cookie:"__Host-pacetion_saml"`
	UserAgent string `header:"User-Agent"`
	RawBody   []byte `contentType:"application/x-www-form-urlencoded"`
}

type answerOutput struct {
	Status    int
	Location  string        `header:"Location"`
	SetCookie []http.Cookie `header:"Set-Cookie"`
}

type connectInput struct {
	Token     string `cookie:"__Host-pacetion_connect" hidden:"true"`
	UserAgent string `header:"User-Agent" hidden:"true"`
	Body      connectBody
}

type connectBody struct {
	Password string `json:"password" maxLength:"200"`
}

type connectOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
	Body      connectedBody
}

type connectedBody struct {
	Target string `json:"target" doc:"The page to open now."`
}

// browserCookie comes back with the answer, which is a form that another site sends. That is what
// SameSite=None is for; the session cookie never needs it.
func browserCookie(value string) http.Cookie {
	return http.Cookie{
		Name: "__Host-pacetion_saml", Value: value, Path: "/", MaxAge: int(requestLifetime.Seconds()),
		HttpOnly: true, Secure: true, SameSite: http.SameSiteNoneMode,
	}
}

func connectCookie(token string, maxAge int) http.Cookie {
	return http.Cookie{
		Name: "__Host-pacetion_connect", Value: token, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	}
}

// maxBody lets a pasted text of 1 MB reach the check, which explains what is wrong with it.
const maxBody = 4 << 20

// Register adds the operations. authed is a group from httpapi.RequireUser.
func (s *Service) Register(public, authed huma.API, cookie httpapi.SessionCookie, accounts *identity.Service) {
	s.registerSettings(httpapi.RequireInstanceAdmin(authed))
	s.registerSignIn(public, cookie, accounts)
}

func (s *Service) registerSettings(admins huma.API) {
	tags := []string{"Installation"}
	use, change := s.paid.ToUse(admins, entitlement.SAML), s.paid.ToChange(admins, entitlement.SAML)
	current := func(ctx context.Context) (*settingsOutput, error) {
		now, err := s.settings(ctx)
		if err != nil {
			return nil, err
		}
		return &settingsOutput{Body: s.toBody(now)}, nil
	}

	huma.Register(use, huma.Operation{
		OperationID: "get-saml", Method: http.MethodGet, Path: "/instance/saml", Tags: tags,
		Summary:     "Get the settings for signing in with SAML",
		Description: "For admins of the installation.",
	}, func(ctx context.Context, _ *struct{}) (*settingsOutput, error) { return current(ctx) })

	huma.Register(change, huma.Operation{
		OperationID: "save-saml", Method: http.MethodPut, Path: "/instance/saml", Tags: tags,
		Summary: "Save the details of the identity provider",
		Description: "For admins of the installation. Metadata without a valid certificate gets 422, and so does an address in a private network " +
			"unless the installation allows it. Another identity provider has to pass a test before people sign in with it; until then they use the present one. " +
			"An outdated version gets 409 with the code `version_conflict`.",
		MaxBodyBytes: maxBody, Errors: []int{http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *changeInput) (*settingsOutput, error) {
		if err := s.save(ctx, httpapi.CurrentUser(ctx).ID, newSettings{
			Version: in.Body.Version, MetadataURL: in.Body.MetadataURL, MetadataXML: in.Body.MetadataXML,
			IDAttribute: in.Body.IDAttribute, Hours: in.Body.SessionHours,
		}); err != nil {
			return nil, err
		}
		return current(ctx)
	})

	huma.Register(change, huma.Operation{
		OperationID: "test-saml", Method: http.MethodPost, Path: "/instance/saml/test", Tags: tags,
		Summary: "Start a test sign-in",
		Description: "Uses the settings that were saved last. Open the address in a new window; get-saml has the result afterwards. " +
			"Without https, the answer is 409 with the code `saml_needs_https`.",
		Errors: []int{http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *testInput) (*startOutput, error) {
		started, err := s.startTest(ctx, httpapi.CurrentUser(ctx).ID, in.Body.Version, in.Browser, in.Body.Target)
		if err != nil {
			return nil, err
		}
		return &startOutput{SetCookie: browserCookie(started.Browser), Body: startedBody{URL: started.URL}}, nil
	})

	huma.Register(use, huma.Operation{
		OperationID: "switch-saml", Method: http.MethodPut, Path: "/instance/saml/switches", Tags: tags,
		Summary: "Turn signing in with SAML on or off",
		Description: "For admins of the installation. Turning on needs an active license, https and a test that passed; otherwise the answer is 403, or 409 with the code " +
			"`saml_needs_https` or `saml_test_required`. Turning off always works. `required` ends the sessions that were started with a password, except those of admins " +
			"of the installation and of owners of workspaces that exist at that moment.",
		Errors: []int{http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *switchesInput) (*settingsOutput, error) {
		if err := s.setSwitches(ctx, httpapi.CurrentUser(ctx).ID, switches(in.Body)); err != nil {
			return nil, err
		}
		return current(ctx)
	})
}

func (s *Service) registerSignIn(public huma.API, cookie httpapi.SessionCookie, accounts *identity.Service) {
	tags := []string{"Account"}
	huma.Register(public, huma.Operation{
		OperationID: "start-saml", Method: http.MethodPost, Path: "/auth/saml/start", Tags: tags,
		Summary: "Start signing in with SAML",
		Description: "Works while the installation lists the feature `saml`. Open the address in the same browser. The identity provider sends the browser back, " +
			"signed in or to a page that says what is missing.",
		Errors: []int{http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *startInput) (*startOutput, error) {
		started, err := s.start(ctx, in.Browser, in.Body.Target)
		if err != nil {
			return nil, err
		}
		return &startOutput{SetCookie: browserCookie(started.Browser), Body: startedBody{URL: started.URL}}, nil
	})

	// Only identity providers use this one, so clients need no description of it. It answers with
	// a page also when something goes wrong, because a person is looking at it.
	huma.Register(public, huma.Operation{
		OperationID: "receive-saml", Method: http.MethodPost, Path: ACSPath, Hidden: true, DefaultStatus: http.StatusSeeOther,
	}, func(ctx context.Context, in *answerInput) (*answerOutput, error) {
		out := &answerOutput{Status: http.StatusSeeOther}
		form, err := url.ParseQuery(string(in.RawBody))
		if err != nil {
			form = url.Values{} // no request belongs to that
		}
		to, err := s.receive(ctx, accounts, received{
			Response: form.Get("SAMLResponse"), RelayState: form.Get("RelayState"), Browser: in.Browser, UserAgent: in.UserAgent,
		})
		if err != nil {
			slog.ErrorContext(ctx, "cannot finish a sign-in with SAML", "error", err)
			to = refusedLanding(reasonRefused, "")
		}
		out.Location = to.Target
		if to.Session != nil {
			out.SetCookie = append(out.SetCookie, cookie.Set(to.Session.Token, 0))
		}
		if to.ConnectToken != "" {
			out.SetCookie = append(out.SetCookie, connectCookie(to.ConnectToken, int(identity.ConnectLifetime.Seconds())))
		}
		return out, nil
	})

	huma.Register(public, huma.Operation{
		OperationID: "connect-saml", Method: http.MethodPost, Path: "/auth/saml/connect", Tags: tags,
		Summary: "Connect an existing account",
		Description: "Finishes the first sign-in of somebody who already has an account, with the password of that account. A wrong one gets 403 with the code `wrong_password` " +
			"and counts as a failed sign-in: after 10 of those within 15 minutes, the answer is 429 with a Retry-After header. After 10 minutes, or without such a sign-in, " +
			"the answer is 410 with the code `connect_expired`.",
		Errors: []int{http.StatusForbidden, http.StatusGone, http.StatusUnprocessableEntity, http.StatusTooManyRequests},
	}, func(ctx context.Context, in *connectInput) (*connectOutput, error) {
		session, target, err := accounts.Connect(ctx, in.Token, in.Body.Password, in.UserAgent)
		if err != nil {
			return nil, err
		}
		return &connectOutput{
			SetCookie: []http.Cookie{cookie.Set(session.Token, 0), connectCookie("", -1)},
			Body:      connectedBody{Target: target},
		}, nil
	})
}
