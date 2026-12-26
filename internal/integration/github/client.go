package github

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Moccilabs/pacetion/internal/platform/outbound"
)

const (
	publicAPI = "https://api.github.com"
	publicWeb = "github.com"
	// maxAnswer is far more than 100 repositories take.
	maxAnswer = 8 << 20
	perPage   = 100
	maxPages  = 100
)

var (
	// errKey means that a private key is none, before GitHub is asked.
	errKey = errors.New("github: this is not a private key")
	// errCredentials means that GitHub does not accept the key for the app.
	errCredentials = errors.New("github: the credentials are refused")
	// errGone means that GitHub knows no such app or installation.
	errGone = errors.New("github: there is no such app or installation")
)

// client asks GitHub for what the app of a workspace may know. It never changes anything there.
type client struct {
	http *outbound.Client
	api  string
	web  string // the host of pages that people open, or empty when any will do
	now  func() time.Time
}

// newClient returns a client for GitHub, or for a server that acts as GitHub in a test.
func newClient(testServer *url.URL) *client {
	if testServer != nil {
		return &client{http: outbound.NewTrusted(), api: testServer.String(), now: time.Now}
	}
	// Private addresses are not needed, whatever the name of GitHub leads to.
	return &client{http: outbound.New(nil, nil), api: publicAPI, web: publicWeb, now: time.Now}
}

// app is who we are for GitHub: an app that the workspace has made there.
type app struct {
	ID  string
	key *rsa.PrivateKey
}

func openApp(id, privateKey string) (app, error) {
	block, _ := pem.Decode([]byte(privateKey))
	if block == nil {
		return app{}, errKey
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return app{ID: id, key: key}, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return app{}, errKey // the reason could quote the key
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return app{}, errKey
	}
	return app{ID: id, key: key}, nil
}

// token proves that a request comes from the app. GitHub accepts at most 10 minutes, and clocks differ.
func (a app) token(now time.Time) (string, error) {
	claims, err := json.Marshal(map[string]any{"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(8 * time.Minute).Unix(), "iss": a.ID})
	if err != nil {
		return "", err
	}
	encode := base64.RawURLEncoding.EncodeToString
	signed := encode([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + encode(claims)
	sum := sha256.Sum256([]byte(signed))
	signature, err := rsa.SignPKCS1v15(rand.Reader, a.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", errKey
	}
	return signed + "." + encode(signature), nil
}

// ask sends one request and reads the answer. Its errors never have a token in them.
func (c *client) ask(ctx context.Context, method, path, token string, answer any) error {
	response, err := c.http.Do(ctx, outbound.Request{
		Method: method, Address: c.api + path, MaxBytes: maxAnswer,
		Header: http.Header{
			"Accept": {"application/vnd.github+json"}, "X-Github-Api-Version": {"2022-11-28"}, "User-Agent": {"Pacetion"},
			"Authorization": {"Bearer " + token},
		},
	})
	switch {
	case err != nil:
		return fmt.Errorf("github: no answer: %w", err)
	case response.Status == http.StatusUnauthorized:
		return errCredentials
	case response.Status == http.StatusNotFound:
		return errGone
	case response.Status != http.StatusOK && response.Status != http.StatusCreated:
		return fmt.Errorf("github: answered with status %d", response.Status)
	}
	if err := json.Unmarshal(response.Body, answer); err != nil {
		return errors.New("github: the answer cannot be read")
	}
	return nil
}

func (c *client) askAs(ctx context.Context, a app, method, path string, answer any) error {
	token, err := a.token(c.now())
	if err != nil {
		return err
	}
	return c.ask(ctx, method, path, token, answer)
}

// appInfo is what GitHub says about the app.
type appInfo struct {
	URL         string            `json:"html_url"`
	Permissions map[string]string `json:"permissions"`
	Events      []string          `json:"events"`
}

func (c *client) app(ctx context.Context, a app) (info appInfo, err error) {
	if err := c.askAs(ctx, a, http.MethodGet, "/app", &info); err != nil {
		return info, err
	}
	return info, c.checkPage(info.URL)
}

// installation is the consent of one account at GitHub, which chose the repositories.
type installation struct {
	ID      int64  `json:"id"`
	URL     string `json:"html_url"`
	Account struct {
		Login string `json:"login"`
	} `json:"account"`
	SuspendedAt *time.Time `json:"suspended_at"`
}

// installation returns an installation of this app. One of another app does not exist for it.
func (c *client) installation(ctx context.Context, a app, id int64) (i installation, err error) {
	if err := c.askAs(ctx, a, http.MethodGet, "/app/installations/"+strconv.FormatInt(id, 10), &i); err != nil {
		return i, err
	}
	if i.ID != id {
		return i, errGone
	}
	return i, c.checkPage(i.URL)
}

// repository is one that an installation shares.
type repository struct {
	ID            int64  `json:"id"`
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
}

// repositories returns everything that an installation shares.
func (c *client) repositories(ctx context.Context, a app, installationID int64) (all []repository, err error) {
	var access struct {
		Token string `json:"token"`
	}
	if err := c.askAs(ctx, a, http.MethodPost, "/app/installations/"+strconv.FormatInt(installationID, 10)+"/access_tokens", &access); err != nil {
		return nil, err
	}
	for page := 1; page <= maxPages; page++ {
		var answer struct {
			Repositories []repository `json:"repositories"`
		}
		if err := c.ask(ctx, http.MethodGet, fmt.Sprintf("/installation/repositories?per_page=%d&page=%d", perPage, page), access.Token, &answer); err != nil {
			return nil, err
		}
		all = append(all, answer.Repositories...)
		if len(answer.Repositories) < perPage {
			return all, nil
		}
	}
	return all, nil
}

// checkPage makes sure that a link which people get leads to GitHub.
func (c *client) checkPage(address string) error {
	u, err := url.Parse(address)
	if err != nil || c.web != "" && (u.Scheme != "https" || u.Host != c.web) {
		return errors.New("github: the answer has a link that does not lead to GitHub")
	}
	return nil
}
