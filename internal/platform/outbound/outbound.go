// Package outbound sends requests to addresses that a user has typed in. Such an address must not
// lead into the network of the server, where other services trust whoever can reach them (AD-9).
package outbound

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"time"

	"code.dny.dev/ssrf"
)

const (
	timeout      = 5 * time.Second
	maxRedirects = 5
)

var (
	// ErrNotHTTPS means that the address, or one that it redirects to, is not https.
	ErrNotHTTPS = errors.New("the address does not start with https://")
	// ErrPrivate means that the address leads to a private network that is not allowed.
	ErrPrivate = errors.New("the address is in a private network")
	// ErrTooLarge means that the answer is longer than the caller accepts.
	ErrTooLarge = errors.New("the answer is too large")
)

// Client loads documents over https.
type Client struct {
	http *http.Client
}

// New returns a client that also reaches the private addresses in allowed. roots is nil except in
// tests.
func New(allowed []netip.Prefix, roots *x509.CertPool) *Client {
	var v4, v6 []netip.Prefix
	for _, p := range allowed {
		if p.Addr().Is4() {
			v4 = append(v4, p)
		} else {
			v6 = append(v6, p)
		}
	}
	guard := ssrf.New(ssrf.WithAnyPort(), ssrf.WithAllowedV4Prefixes(v4...), ssrf.WithAllowedV6Prefixes(v6...))
	// Control runs after the name was looked up, for the address that is really dialed. A name that
	// changes its address between a check and the request cannot get around it.
	dialer := &net.Dialer{Timeout: timeout, Control: guard.Safe}
	return &Client{http: &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:               nil, // a proxy would look the name up again, on its own
			DialContext:         dialer.DialContext,
			TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
			TLSHandshakeTimeout: timeout,
			DisableKeepAlives:   true,
		},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if r.URL.Scheme != "https" {
				return ErrNotHTTPS
			}
			if len(via) >= maxRedirects {
				return errors.New("too many redirects")
			}
			return nil
		},
	}}
}

// Get returns the document at the address, up to maxBytes. The error does not repeat the address,
// which can contain a secret.
func (c *Client) Get(ctx context.Context, address string, maxBytes int64) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, ErrNotHTTPS
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, ErrNotHTTPS
	}
	response, err := c.http.Do(request)
	if err != nil {
		if errors.Is(err, ssrf.ErrProhibitedIP) {
			return nil, ErrPrivate
		}
		var wrapped *url.Error
		if errors.As(err, &wrapped) {
			err = wrapped.Err
		}
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the server answered with status %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxBytes {
		return nil, ErrTooLarge
	}
	return body, nil
}
