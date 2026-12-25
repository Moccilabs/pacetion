package httpapi

import (
	"net/http"
	"net/url"
	"testing"
)

func TestSessionCookieOnHTTPS(t *testing.T) {
	t.Parallel()
	c := NewSessionCookie(&url.URL{Scheme: "https", Host: "pacetion.example.com"}).Set("token", 60)
	if c.Name != "__Host-pacetion_session" {
		t.Errorf("name = %q", c.Name)
	}
	if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
		t.Errorf("Secure = %v, HttpOnly = %v, SameSite = %v", c.Secure, c.HttpOnly, c.SameSite)
	}
	// Browsers refuse a __Host- cookie with another path or with a domain.
	if c.Path != "/" || c.Domain != "" {
		t.Errorf("Path = %q, Domain = %q", c.Path, c.Domain)
	}
}
