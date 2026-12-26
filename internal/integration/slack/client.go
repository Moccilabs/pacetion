package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Moccilabs/pacetion/internal/platform/mail"
	"github.com/Moccilabs/pacetion/internal/platform/outbound"
)

const (
	publicAPI = "https://slack.com/api"
	// maxAnswer is far more than one page of people takes.
	maxAnswer = 8 << 20
	perPage   = 200 // what Slack recommends
	maxPages  = 500
	// defaultPause is how long Slack is left alone when it does not say for how long.
	defaultPause = 30 * time.Second
	maxPause     = time.Hour
)

// permissions are the scopes that the bot token needs. The page and README.md name them too.
var permissions = []string{"chat:write", "im:write", "users:read", "users:read.email"}

// errUnclear means that nobody knows whether Slack did what it was asked to: there was no answer, or
// none that says so.
var errUnclear = errors.New("slack: the answer got lost")

// errNotSent means that the request never reached Slack.
var errNotSent = errors.New("slack: cannot be reached")

// refusal is an answer that says no. Its text is a code of Slack.
type refusal string

func (r refusal) Error() string { return "slack: " + string(r) }

// pauseError means that Slack got too many requests, and did nothing.
type pauseError time.Duration

func (p pauseError) Error() string { return "slack: too many requests" }

// after returns how long Slack wants to be left alone, if that is why it said no.
func after(err error) (time.Duration, bool) {
	var pause pauseError
	return time.Duration(pause), errors.As(err, &pause)
}

// isRefusal reports whether Slack said no with one of these codes.
func isRefusal(err error, codes ...string) bool {
	var r refusal
	return errors.As(err, &r) && slices.Contains(codes, string(r))
}

// isFailure reports whether an answer says that Slack itself does not work now, whoever asks.
func isFailure(err error) bool {
	return isRefusal(err, "internal_error", "fatal_error", "service_unavailable", "org_login_required")
}

// client asks Slack on behalf of the app of a workspace. Its errors never have a token in them.
type client struct {
	http *outbound.Client
	api  string
}

// newClient returns a client for Slack, or for a server that acts as Slack in a test.
func newClient(testServer *url.URL) *client {
	if testServer != nil {
		return &client{http: outbound.NewTrusted(), api: testServer.String() + "/api"}
	}
	// Private addresses are not needed, whatever the name of Slack leads to.
	return &client{http: outbound.New(nil, nil), api: publicAPI}
}

// call runs one method. All of them take a form, and some of them nothing else.
func (c *client) call(ctx context.Context, token, method string, form url.Values, answer any) (http.Header, error) {
	response, err := c.http.Do(ctx, outbound.Request{
		Method: http.MethodPost, Address: c.api + "/" + method, MaxBytes: maxAnswer, Body: []byte(form.Encode()),
		Header: http.Header{
			"Authorization": {"Bearer " + token}, "Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"application/json"}, "User-Agent": {"Pacetion"},
		},
	})
	var dial *net.OpError
	var name *net.DNSError
	switch {
	case errors.As(err, &name), errors.As(err, &dial) && dial.Op == "dial", errors.Is(err, outbound.ErrPrivate):
		return nil, fmt.Errorf("%w: %w", errNotSent, err)
	case err != nil:
		return nil, fmt.Errorf("%w: %w", errUnclear, err)
	case response.Status == http.StatusTooManyRequests:
		return nil, pauseOf(response.Header)
	case response.Status != http.StatusOK:
		return nil, fmt.Errorf("%w: status %d", errUnclear, response.Status)
	}
	var said struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(response.Body, &said); err != nil || !said.OK && said.Error == "" {
		return nil, fmt.Errorf("%w: it cannot be read", errUnclear)
	}
	switch {
	case said.OK:
	case said.Error == "ratelimited", said.Error == "rate_limited":
		return nil, pauseOf(response.Header)
	default:
		return nil, refusal(said.Error)
	}
	if answer != nil {
		if err := json.Unmarshal(response.Body, answer); err != nil {
			return nil, fmt.Errorf("%w: it cannot be read", errUnclear)
		}
	}
	return response.Header, nil
}

func pauseOf(header http.Header) pauseError {
	seconds, err := strconv.Atoi(header.Get("Retry-After"))
	if err != nil {
		return pauseError(defaultPause)
	}
	return pauseError(min(max(time.Duration(seconds)*time.Second, time.Second), maxPause))
}

// identity is who a token belongs to.
type identity struct {
	TeamID  string `json:"team_id"`
	URL     string `json:"url"` // of the Slack workspace
	BotID   string `json:"bot_id"`
	Account string `json:"-"` // such as acme.slack.com
	// Missing are the permissions that the token lacks.
	Missing []string `json:"-"`
}

func (c *client) whoIs(ctx context.Context, token string) (who identity, err error) {
	header, err := c.call(ctx, token, "auth.test", nil, &who)
	if err != nil {
		return who, err
	}
	u, err := url.Parse(who.URL)
	if err != nil || u.Host == "" || who.TeamID == "" {
		return who, fmt.Errorf("%w: it cannot be read", errUnclear)
	}
	who.Account = u.Host
	// Slack names what a token may do with every answer. Without that, only a try can tell.
	if granted := header.Get("X-Oauth-Scopes"); granted != "" {
		scopes := strings.FieldsFunc(granted, func(r rune) bool { return r == ',' || r == ' ' })
		for _, scope := range permissions {
			if !slices.Contains(scopes, scope) {
				who.Missing = append(who.Missing, scope)
			}
		}
	}
	return who, nil
}

type user struct {
	ID      string `json:"id"`
	Deleted bool   `json:"deleted"`
	IsBot   bool   `json:"is_bot"`
	Profile struct {
		Email string `json:"email"`
	} `json:"profile"`
}

// isPerson leaves out apps, and those who can no longer sign in.
func (u user) isPerson() bool { return u.ID != "" && !u.Deleted && !u.IsBot }

// people calls add for everyone at Slack with an email address, one page after the other. It waits
// when Slack wants a pause.
func (c *client) people(ctx context.Context, token string, add func(email, id string)) error {
	cursor := ""
	for range maxPages {
		var page struct {
			Members []user `json:"members"`
			Next    struct {
				Cursor string `json:"next_cursor"`
			} `json:"response_metadata"`
		}
		_, err := c.call(ctx, token, "users.list", url.Values{"limit": {strconv.Itoa(perPage)}, "cursor": {cursor}}, &page)
		if pause, ok := after(err); ok {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(pause):
				continue
			}
		}
		if err != nil {
			return err
		}
		for _, u := range page.Members {
			if email := mail.NormalizeAddress(u.Profile.Email); email != "" && u.isPerson() {
				add(email, u.ID)
			}
		}
		if cursor = page.Next.Cursor; cursor == "" {
			return nil
		}
	}
	return errors.New("slack: too many people")
}

// find returns the ID of the person with an email address, or "" when Slack knows nobody with it.
func (c *client) find(ctx context.Context, token, email string) (string, error) {
	var answer struct {
		User user `json:"user"`
	}
	_, err := c.call(ctx, token, "users.lookupByEmail", url.Values{"email": {email}}, &answer)
	if isRefusal(err, "users_not_found", "user_not_found") {
		return "", nil
	}
	if err != nil || !answer.User.isPerson() {
		return "", err
	}
	return answer.User.ID, nil
}

// converse returns the conversation of the app with one person, and starts it if there is none yet.
func (c *client) converse(ctx context.Context, token, id string) (string, error) {
	var answer struct {
		Channel struct {
			ID string `json:"id"`
		} `json:"channel"`
	}
	if _, err := c.call(ctx, token, "conversations.open", url.Values{"users": {id}}, &answer); err != nil {
		return "", err
	}
	if answer.Channel.ID == "" {
		return "", fmt.Errorf("%w: it cannot be read", errUnclear)
	}
	return answer.Channel.ID, nil
}

// post sends a message to a conversation. Doing it again sends it again.
func (c *client) post(ctx context.Context, token, conversation string, m Message) error {
	form, err := m.form()
	if err != nil {
		return err
	}
	form.Set("channel", conversation)
	_, err = c.call(ctx, token, "chat.postMessage", form, nil)
	return err
}
