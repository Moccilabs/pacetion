package clerk

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Moccilabs/pacetion/internal/platform/outbound"
)

const (
	// maxAnswer is enough for pageSize people with everything that Clerk stores about them.
	maxAnswer = 16 << 20
	// pageSize is how many people Clerk lists at most for one request with IDs.
	pageSize = 100
)

// api asks Clerk about people.
type api struct {
	web       *outbound.Client
	address   string
	secretKey string
}

// person is somebody at Clerk, with what Pacetion needs to know.
type person struct {
	ID             string `json:"id"`
	FirstName      string `json:"first_name"`
	LastName       string `json:"last_name"`
	Banned         bool   `json:"banned"`
	PrimaryEmailID string `json:"primary_email_address_id"`
	Emails         []struct {
		ID           string `json:"id"`
		Address      string `json:"email_address"`
		Verification *struct {
			Status string `json:"status"`
		} `json:"verification"`
	} `json:"email_addresses"`
}

// email returns the main address if it is confirmed, and nothing otherwise.
func (p person) email() string {
	for _, e := range p.Emails {
		if e.ID == p.PrimaryEmailID && e.Verification != nil && e.Verification.Status == "verified" {
			return e.Address
		}
	}
	return ""
}

func (p person) name() string { return strings.TrimSpace(p.FirstName + " " + p.LastName) }

func (a *api) request(method, path string) outbound.Request {
	return outbound.Request{Method: method, Address: a.address + "/v1" + path, MaxBytes: maxAnswer, Header: http.Header{
		"Authorization": {"Bearer " + a.secretKey}, "Accept": {"application/json"}, "User-Agent": {"Pacetion"},
	}}
}

// do sends a request, and reads the answer into out if there is one. missing tells that Clerk does not
// know what the path names.
func (a *api) do(ctx context.Context, method, path string, out any) (missing bool, err error) {
	response, err := a.web.Do(ctx, a.request(method, path))
	if err != nil {
		return false, fmt.Errorf("ask Clerk: %w", err)
	}
	if response.Status == http.StatusNotFound {
		return true, nil
	}
	if response.Status != http.StatusOK {
		return false, fmt.Errorf("ask Clerk: status %d", response.Status)
	}
	if out == nil {
		return false, nil
	}
	if err := json.Unmarshal(response.Body, out); err != nil {
		return false, fmt.Errorf("ask Clerk: the answer makes no sense: %w", err)
	}
	return false, nil
}

// person returns nil when Clerk has nobody with the ID.
func (a *api) person(ctx context.Context, id string) (*person, error) {
	var p person
	missing, err := a.do(ctx, http.MethodGet, "/users/"+url.PathEscape(id), &p)
	if err != nil || missing {
		return nil, err
	}
	if p.ID != id {
		return nil, fmt.Errorf("ask Clerk: the answer is not about %s", id)
	}
	return &p, nil
}

// people returns those of up to pageSize IDs that Clerk has.
func (a *api) people(ctx context.Context, ids []string) (map[string]person, error) {
	query := url.Values{"user_id": ids, "limit": {strconv.Itoa(pageSize)}}
	var list []person
	missing, err := a.do(ctx, http.MethodGet, "/users?"+query.Encode(), &list)
	if err != nil {
		return nil, err
	}
	if missing {
		return nil, fmt.Errorf("ask Clerk: %s has no list of people", a.address)
	}
	found := make(map[string]person, len(list))
	for _, p := range list {
		found[p.ID] = p
	}
	return found, nil
}

// endSession signs a browser out. It is no error when the session has ended already.
func (a *api) endSession(ctx context.Context, id string) error {
	_, err := a.do(ctx, http.MethodPost, "/sessions/"+url.PathEscape(id)+"/revoke", nil)
	return err
}
