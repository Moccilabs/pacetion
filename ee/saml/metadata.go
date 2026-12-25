package saml

import (
	"bytes"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/crewjam/saml"
	xrv "github.com/mattermost/xml-roundtrip-validator"
)

const (
	maxMetadata = 1 << 20 // bytes
	maxEntityID = 1024    // characters, as in the standard

	// minKeyBits is what every authority recommends for RSA since 2013.
	minKeyBits = 2048
)

// identityProvider is what Pacetion needs to know from the metadata.
type identityProvider struct {
	EntityID string
	// SignInURL takes the request in its query, which is the only way that Pacetion sends one.
	SignInURL string
	// Certificates have the keys that may sign answers. A provider has two of them for a while when
	// it replaces one.
	Certificates []*x509.Certificate
}

// same tells whether two versions of the metadata mean the same. Some providers write a new date
// or signature into theirs for every request.
func (p identityProvider) same(other identityProvider) bool {
	return p.EntityID == other.EntityID && p.SignInURL == other.SignInURL &&
		slices.EqualFunc(p.Certificates, other.Certificates, (*x509.Certificate).Equal)
}

// metadataProblem explains to an admin why metadata cannot be used.
type metadataProblem string

func (p metadataProblem) Error() string { return string(p) }

const (
	errNoMetadata   metadataProblem = "This is not the metadata of an identity provider. Look for an XML text with an EntityDescriptor in it."
	errManyEntities metadataProblem = "This describes several identity providers. Use the metadata of a single one."
	errNoSignIn     metadataProblem = "This has no https address for signing in with the HTTP-Redirect binding, which Pacetion needs."
	errWantsSigned  metadataProblem = "This identity provider accepts only signed requests, and Pacetion does not sign them. Turn that off at the identity provider."
	errNoCert       metadataProblem = "This has no certificate for signatures, so Pacetion could not check the answers."
	errNotRSA       metadataProblem = "Pacetion needs an RSA certificate, and this has only one of another kind. Choose RSA for signatures at the identity provider."
	errWeakKey      metadataProblem = "The key in this certificate is too weak. It needs at least 2048 bits for RSA."
)

// parseMetadata reads what an identity provider says about itself. The error is a
// metadataProblem.
func parseMetadata(data []byte, now time.Time) (identityProvider, error) {
	if len(data) > maxMetadata {
		return identityProvider{}, metadataProblem("This is larger than 1 MB.")
	}
	entity, err := findEntity(bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	if err != nil {
		return identityProvider{}, err
	}
	role := entity.IDPSSODescriptors[0]
	p := identityProvider{EntityID: entity.EntityID}
	if p.EntityID == "" || len([]rune(p.EntityID)) > maxEntityID {
		return identityProvider{}, errNoMetadata
	}
	for _, endpoint := range role.SingleSignOnServices {
		u, err := url.Parse(endpoint.Location)
		if endpoint.Binding == saml.HTTPRedirectBinding && err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil {
			p.SignInURL = u.String()
			break
		}
	}
	if p.SignInURL == "" {
		return identityProvider{}, errNoSignIn
	}
	if role.WantAuthnRequestsSigned != nil && *role.WantAuthnRequestsSigned {
		return identityProvider{}, errWantsSigned
	}
	p.Certificates, err = signingCertificates(role.KeyDescriptors, now)
	return p, err
}

func findEntity(data []byte) (saml.EntityDescriptor, error) {
	if xrv.Validate(bytes.NewReader(data)) != nil {
		return saml.EntityDescriptor{}, errNoMetadata
	}
	var one saml.EntityDescriptor
	candidates := []saml.EntityDescriptor{}
	if xml.Unmarshal(data, &one) == nil {
		candidates = append(candidates, one)
	} else {
		var many saml.EntitiesDescriptor
		if xml.Unmarshal(data, &many) != nil {
			return saml.EntityDescriptor{}, errNoMetadata
		}
		candidates = append(candidates, many.EntityDescriptors...)
	}
	candidates = slices.DeleteFunc(candidates, func(e saml.EntityDescriptor) bool { return len(e.IDPSSODescriptors) == 0 })
	switch len(candidates) {
	case 0:
		return saml.EntityDescriptor{}, errNoMetadata
	case 1:
		return candidates[0], nil
	}
	return saml.EntityDescriptor{}, errManyEntities
}

// signingCertificates returns those with an RSA key that are valid now or will be later.
func signingCertificates(keys []saml.KeyDescriptor, now time.Time) ([]*x509.Certificate, error) {
	var usable []*x509.Certificate
	var ended time.Time
	weak, notRSA := false, false
	for _, key := range keys {
		if key.Use != "" && key.Use != "signing" {
			continue
		}
		for _, entry := range key.KeyInfo.X509Data.X509Certificates {
			der, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(entry.Data), ""))
			if err != nil {
				continue
			}
			certificate, err := x509.ParseCertificate(der)
			if err != nil {
				continue
			}
			public, ok := certificate.PublicKey.(*rsa.PublicKey)
			if !ok {
				notRSA = true
				continue
			}
			if public.N.BitLen() < minKeyBits {
				weak = true
				continue
			}
			if now.After(certificate.NotAfter) {
				if certificate.NotAfter.After(ended) {
					ended = certificate.NotAfter
				}
				continue
			}
			usable = append(usable, certificate)
		}
	}
	switch {
	case len(usable) > 0:
		return usable, nil
	case !ended.IsZero():
		return nil, metadataProblem(fmt.Sprintf("The certificate in this expired on %s. Get the current metadata from the identity provider.",
			ended.UTC().Format("2 Jan 2006")))
	case weak:
		return nil, errWeakKey
	case notRSA:
		return nil, errNotRSA
	}
	return nil, errNoCert
}
