package saml

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/Moccilabs/pacetion/ee/saml/samltest"
)

// E15-REQ-01
func TestParseMetadata(t *testing.T) {
	t.Parallel()
	now := time.Now()
	idp := samltest.New(testIssuer)
	good := idp.Metadata()
	p, err := parseMetadata([]byte(good), now)
	if err != nil || p.EntityID != testIssuer || p.SignInURL != "https://idp.example.com/sso" || len(p.Certificates) != 1 {
		t.Fatalf("%+v, %v", p, err)
	}
	body := strings.TrimPrefix(good, "<?xml version=\"1.0\"?>\n")
	several := func(entities ...string) string {
		return `<md:EntitiesDescriptor xmlns:md="urn:oasis:names:tc:SAML:2.0:metadata">` + strings.Join(entities, "") + `</md:EntitiesDescriptor>`
	}
	serviceProvider := `<md:EntityDescriptor xmlns:md="urn:oasis:names:tc:SAML:2.0:metadata" entityID="x"/>`
	for name, text := range map[string]string{
		"byte order mark": "\ufeff" + good, "white space": "\n " + body + "\n", "one of several": several(serviceProvider, body),
		"key for everything": strings.Replace(good, ` use="signing"`, "", 1),
	} {
		if other, err := parseMetadata([]byte(text), now); err != nil || !other.same(p) {
			t.Errorf("%s: %+v, %v", name, other, err)
		}
	}
	// Pacetion cannot check the signatures of other keys, so such a certificate is left out.
	ec := ellipticCertificate(t, now)
	key := good[strings.Index(good, "<md:KeyDescriptor"):strings.Index(good, "<md:SingleSignOnService")]
	certificate := base64.StdEncoding.EncodeToString(idp.Certificate)
	onlyElliptic := strings.Replace(good, certificate, ec, 1)
	if both, err := parseMetadata([]byte(strings.Replace(onlyElliptic, "<md:SingleSignOnService", key+"<md:SingleSignOnService", 1)), now); err != nil || !both.same(p) {
		t.Errorf("an EC certificate next to one with RSA: %+v, %v", both, err)
	}
	expired := samltest.New(testIssuer).Until(time.Date(2025, 3, 1, 12, 0, 0, 0, time.UTC)).Metadata()
	for name, tc := range map[string]struct{ text, problem string }{
		"empty":              {"", "not the metadata"},
		"a web page":         {"<!doctype html><html><body>Sign in</body></html>", "not the metadata"},
		"no provider":        {serviceProvider, "not the metadata"},
		"two providers":      {several(body, body), "several identity providers"},
		"no certificate":     {strings.Replace(good, `use="signing"`, `use="encryption"`, 1), "no certificate"},
		"broken certificate": {strings.Replace(good, "<ds:X509Certificate>", "<ds:X509Certificate>AAAA", 1), "no certificate"},
		"no RSA":             {onlyElliptic, "needs an RSA certificate"},
		"expired":            {expired, "expired on 1 Mar 2025"},
		"no https":           {strings.Replace(good, "https://idp.example.com/sso", "http://idp.example.com/sso", 1), "no https address"},
		"a script":           {strings.Replace(good, "https://idp.example.com/sso", "javascript:alert(1)", 1), "not the metadata"},
		"only post":          {strings.Replace(good, "HTTP-Redirect", "HTTP-POST", 1), "no https address"},
		"signed requests":    {strings.Replace(good, "<md:IDPSSODescriptor ", `<md:IDPSSODescriptor WantAuthnRequestsSigned="true" `, 1), "only signed requests"},
		"too large":          {good + strings.Repeat(" ", maxMetadata), "larger than 1 MB"},
	} {
		if _, err := parseMetadata([]byte(tc.text), now); err == nil || !strings.Contains(err.Error(), tc.problem) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func ellipticCertificate(t *testing.T, now time.Time) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(der)
}

func TestLocalPath(t *testing.T) {
	t.Parallel()
	for target, want := range map[string]string{
		"/acme/work?view=1#x": "/acme/work?view=1#x", "/": "/", "": "/", "//evil.com": "/", `/\evil.com`: "/", "https://evil.com": "/",
		"javascript:alert(1)": "/", "/a\nb": "/", "acme": "/", "/" + strings.Repeat("a", maxTarget): "/", "/\t/evil.com": "/", "/invite/secret": "/", "/%69nvite/secret": "/", "/join/secret?x=1": "/",
	} {
		if got := localPath(target); got != want {
			t.Errorf("%q leads to %q", target, got)
		}
	}
}
