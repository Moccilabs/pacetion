package outbound

import (
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

var loopback = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}

func serve(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *x509.CertPool) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	return server, roots
}

func TestGet(t *testing.T) {
	t.Parallel()
	server, roots := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte("0123456789"))
		case "/moved":
			http.Redirect(w, r, "/ok", http.StatusFound)
		case "/plain":
			http.Redirect(w, r, "http://127.0.0.1/ok", http.StatusFound)
		case "/private":
			http.Redirect(w, r, "https://169.254.169.254/latest", http.StatusFound)
		case "/circle":
			http.Redirect(w, r, "/circle", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	})
	c := New(loopback, roots)
	for path, want := range map[string]error{"/ok": nil, "/moved": nil, "/plain": ErrNotHTTPS, "/private": ErrPrivate} {
		body, err := c.Get(t.Context(), server.URL+path, 10)
		if !errors.Is(err, want) || want == nil && string(body) != "0123456789" {
			t.Errorf("%s: %q, %v, want %v", path, body, err, want)
		}
	}
	for path, limit := range map[string]int64{"/ok": 9, "/circle": 10, "/missing": 1000} {
		body, err := c.Get(t.Context(), server.URL+path+"?secret=1", limit)
		if err == nil || body != nil {
			t.Errorf("%s: %q, %v", path, body, err)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: the error repeats the address: %v", path, err)
		}
	}
}

// E15-REQ-01
func TestPrivateAddresses(t *testing.T) {
	t.Parallel()
	server, roots := serve(t, func(http.ResponseWriter, *http.Request) { t.Error("the request arrived") })
	port := server.URL[strings.LastIndex(server.URL, ":"):]
	for _, address := range []string{
		server.URL, "https://localhost" + port, "https://[::1]" + port, "https://[::ffff:127.0.0.1]" + port,
		"https://10.0.0.1", "https://172.16.0.1", "https://192.168.1.1", "https://169.254.169.254", "https://0.0.0.0" + port, "https://[fd00::1]", "https://[fe80::1]",
	} {
		if _, err := New(nil, roots).Get(t.Context(), address, 10); !errors.Is(err, ErrPrivate) {
			// A machine without IPv6 fails before it dials.
			if strings.Contains(address, "[") && err != nil {
				continue
			}
			t.Errorf("%s: %v", address, err)
		}
	}
	for _, address := range []string{"http://example.com", "file:///etc/passwd", "ftp://example.com", "example.com", "https://", "%"} {
		if _, err := New(loopback, roots).Get(t.Context(), address, 10); !errors.Is(err, ErrNotHTTPS) {
			t.Errorf("%s: %v", address, err)
		}
	}
}

// Only a client for an address from the configuration may use http and private addresses.
func TestDo(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Got", r.Method+" "+r.Header.Get("Authorization")+" "+string(body))
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("0123456789"))
	}))
	t.Cleanup(server.Close)
	r := Request{Method: http.MethodPost, Address: server.URL, Header: http.Header{"Authorization": {"Bearer x"}}, Body: []byte("hello"), MaxBytes: 10}
	if _, err := New(loopback, nil).Do(t.Context(), r); !errors.Is(err, ErrNotHTTPS) {
		t.Errorf("the client for addresses that people type in: %v", err)
	}
	response, err := NewTrusted().Do(t.Context(), r)
	if err != nil || response.Status != http.StatusTeapot || string(response.Body) != "0123456789" || response.Header.Get("X-Got") != "POST Bearer x hello" {
		t.Errorf("%+v, %v", response, err)
	}
	r.MaxBytes = 9
	if _, err := NewTrusted().Do(t.Context(), r); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a longer answer: %v", err)
	}
}
