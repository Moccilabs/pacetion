// Package samltest is an identity provider for tests. It writes XML in its canonical form by hand
// and signs that, without the libraries that the real code checks it with. So a mistake in one of
// them does not cancel itself out.
package samltest

import (
	"compress/flate"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	_ "crypto/sha1" // some tests need a weak method
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"math/big"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// Persistent and Email are formats of a NameID.
	Persistent = "urn:oasis:names:tc:SAML:2.0:nameid-format:persistent"
	Email      = "urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress"

	namespaceSAML = "urn:oasis:names:tc:SAML:2.0:assertion"
	namespaceDS   = "http://www.w3.org/2000/09/xmldsig#"
	excC14N       = "http://www.w3.org/2001/10/xml-exc-c14n#"
)

// IdP is an identity provider with one key.
type IdP struct {
	EntityID, SignInURL string
	Key                 *rsa.PrivateKey
	Certificate         []byte // DER
}

// keys are expensive, so tests share them.
var keys = [2]func() *rsa.PrivateKey{sync.OnceValue(newKey), sync.OnceValue(newKey)}

func newKey() *rsa.PrivateKey {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return key
}

// New returns an identity provider whose certificate is valid for a year.
func New(entityID string) *IdP { return with(keys[0](), entityID) }

// NewOtherKey returns one with the same name but another key, like an attacker or a provider that
// has replaced its certificate.
func NewOtherKey(entityID string) *IdP { return with(keys[1](), entityID) }

func with(key *rsa.PrivateKey, entityID string) *IdP {
	p := &IdP{EntityID: entityID, SignInURL: "https://idp.example.com/sso", Key: key}
	return p.Until(time.Now().Add(365 * 24 * time.Hour))
}

// Until replaces the certificate by one that ends at that time.
func (p *IdP) Until(end time.Time) *IdP {
	template := &x509.Certificate{
		SerialNumber: big.NewInt(end.UnixNano()), Subject: pkix.Name{CommonName: "idp.example.com"},
		NotBefore: end.Add(-2 * 365 * 24 * time.Hour), NotAfter: end,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, p.Key.Public(), p.Key)
	if err != nil {
		panic(err)
	}
	p.Certificate = der
	return p
}

// Metadata describes the provider.
func (p *IdP) Metadata() string {
	return fmt.Sprintf(`<?xml version="1.0"?>
<md:EntityDescriptor xmlns:md="urn:oasis:names:tc:SAML:2.0:metadata" entityID="%s">
  <md:IDPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol">
    <md:KeyDescriptor use="signing"><ds:KeyInfo xmlns:ds="%s"><ds:X509Data><ds:X509Certificate>%s</ds:X509Certificate></ds:X509Data></ds:KeyInfo></md:KeyDescriptor>
    <md:SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location="%s"/>
  </md:IDPSSODescriptor>
</md:EntityDescriptor>`, escape(p.EntityID), namespaceDS, base64.StdEncoding.EncodeToString(p.Certificate), escape(p.SignInURL))
}

// Request is what Pacetion asks for.
type Request struct {
	ID, Issuer, ACS, RelayState, NameIDFormat string
}

// ReadRequest reads the address that Pacetion sends a browser to.
func ReadRequest(address string) (Request, error) {
	u, err := url.Parse(address)
	if err != nil {
		return Request{}, err
	}
	packed, err := base64.StdEncoding.DecodeString(u.Query().Get("SAMLRequest"))
	if err != nil {
		return Request{}, err
	}
	text, err := io.ReadAll(flate.NewReader(strings.NewReader(string(packed))))
	if err != nil {
		return Request{}, err
	}
	var request struct {
		ID     string `xml:"ID,attr"`
		ACS    string `xml:"AssertionConsumerServiceURL,attr"`
		Issuer string `xml:"Issuer"`
		Policy struct {
			Format string `xml:"Format,attr"`
		} `xml:"NameIDPolicy"`
	}
	err = xml.Unmarshal(text, &request)
	return Request{ID: request.ID, Issuer: request.Issuer, ACS: request.ACS, RelayState: u.Query().Get("RelayState"), NameIDFormat: request.Policy.Format}, err
}

// Answer is what the provider says. Tests change single fields of a valid one.
type Answer struct {
	ID, Issuer, Audience, Recipient, InResponseTo string
	NameID, NameIDFormat                          string // NameID is XML
	Attributes                                    []Attribute
	NotBefore, NotOnOrAfter                       time.Time
	// ConfirmUntil is the end of the subject confirmation, NotOnOrAfter if it is zero.
	ConfirmUntil time.Time
	// SignatureMethod and DigestMethod are RSA and SHA-256 if they are empty.
	SignatureMethod, DigestMethod string
	Hash                          crypto.Hash
}

// Attribute is one value.
type Attribute struct{ Name, Value string }

// Answer returns a valid answer to the request, for a person.
func (p *IdP) Answer(r Request, subject, email, name string) Answer {
	now := time.Now()
	return Answer{
		ID: "_" + rand.Text(), Issuer: p.EntityID, Audience: r.Issuer, Recipient: r.ACS, InResponseTo: r.ID,
		NameID: escape(subject), NameIDFormat: Persistent,
		Attributes: []Attribute{{"email", email}, {"displayName", name}},
		NotBefore:  now.Add(-time.Minute), NotOnOrAfter: now.Add(5 * time.Minute),
	}
}

const zulu = "2006-01-02T15:04:05Z"

func stamp(t time.Time) string { return t.UTC().Format(zulu) }

// parts returns the assertion in canonical form, cut in two where the signature goes.
func (a Answer) parts() (before, after string) {
	until := a.ConfirmUntil
	if until.IsZero() {
		until = a.NotOnOrAfter
	}
	before = fmt.Sprintf(`<saml:Assertion xmlns:saml="%s" ID="%s" IssueInstant="%s" Version="2.0"><saml:Issuer>%s</saml:Issuer>`,
		namespaceSAML, a.ID, stamp(a.NotBefore), escape(a.Issuer))
	var b strings.Builder
	fmt.Fprintf(&b, `<saml:Subject><saml:NameID Format="%s">%s</saml:NameID>`, a.NameIDFormat, a.NameID)
	fmt.Fprintf(&b, `<saml:SubjectConfirmation Method="urn:oasis:names:tc:SAML:2.0:cm:bearer"><saml:SubjectConfirmationData InResponseTo="%s" NotOnOrAfter="%s" Recipient="%s"></saml:SubjectConfirmationData></saml:SubjectConfirmation></saml:Subject>`,
		a.InResponseTo, stamp(until), escape(a.Recipient))
	fmt.Fprintf(&b, `<saml:Conditions NotBefore="%s" NotOnOrAfter="%s"><saml:AudienceRestriction><saml:Audience>%s</saml:Audience></saml:AudienceRestriction></saml:Conditions>`,
		stamp(a.NotBefore), stamp(a.NotOnOrAfter), escape(a.Audience))
	fmt.Fprintf(&b, `<saml:AuthnStatement AuthnInstant="%s"><saml:AuthnContext><saml:AuthnContextClassRef>urn:oasis:names:tc:SAML:2.0:ac:classes:unspecified</saml:AuthnContextClassRef></saml:AuthnContext></saml:AuthnStatement>`, stamp(a.NotBefore))
	b.WriteString(`<saml:AttributeStatement>`)
	for _, attribute := range a.Attributes {
		fmt.Fprintf(&b, `<saml:Attribute Name="%s"><saml:AttributeValue>%s</saml:AttributeValue></saml:Attribute>`, escape(attribute.Name), escape(attribute.Value))
	}
	b.WriteString(`</saml:AttributeStatement></saml:Assertion>`)
	return before, b.String()
}

// Unsigned returns the assertion without a signature.
func (a Answer) Unsigned() string {
	before, after := a.parts()
	return before + after
}

// Signature returns a signature by the provider over the text, which is the canonical form of the
// element with the ID.
func (p *IdP) Signature(canonical string, a Answer, id string) string {
	hash, method, digest := a.Hash, a.SignatureMethod, a.DigestMethod
	if hash == 0 {
		hash = crypto.SHA256
	}
	if method == "" {
		method = "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256"
	}
	if digest == "" {
		digest = "http://www.w3.org/2001/04/xmlenc#sha256"
	}
	sum := func(s string) []byte {
		h := hash.New()
		h.Write([]byte(s))
		return h.Sum(nil)
	}
	info := fmt.Sprintf(`<ds:SignedInfo xmlns:ds="%s"><ds:CanonicalizationMethod Algorithm="%s"></ds:CanonicalizationMethod><ds:SignatureMethod Algorithm="%s"></ds:SignatureMethod><ds:Reference URI="#%s"><ds:Transforms><ds:Transform Algorithm="http://www.w3.org/2000/09/xmldsig#enveloped-signature"></ds:Transform><ds:Transform Algorithm="%s"></ds:Transform></ds:Transforms><ds:DigestMethod Algorithm="%s"></ds:DigestMethod><ds:DigestValue>%s</ds:DigestValue></ds:Reference></ds:SignedInfo>`,
		namespaceDS, excC14N, method, id, excC14N, digest, base64.StdEncoding.EncodeToString(sum(canonical)))
	value, err := rsa.SignPKCS1v15(rand.Reader, p.Key, hash, sum(info))
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf(`<ds:Signature xmlns:ds="%s">%s<ds:SignatureValue>%s</ds:SignatureValue><ds:KeyInfo><ds:X509Data><ds:X509Certificate>%s</ds:X509Certificate></ds:X509Data></ds:KeyInfo></ds:Signature>`,
		namespaceDS, info, base64.StdEncoding.EncodeToString(value), base64.StdEncoding.EncodeToString(p.Certificate))
}

// Sign returns the assertion with its signature.
func (p *IdP) Sign(a Answer) string {
	before, after := a.parts()
	return before + p.Signature(before+after, a, a.ID) + after
}

// Response puts XML into a response that says that everything went well.
func Response(content ...string) string {
	return fmt.Sprintf(`<samlp:Response xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" ID="_%x" Version="2.0"><samlp:Status><samlp:StatusCode Value="urn:oasis:names:tc:SAML:2.0:status:Success"></samlp:StatusCode></samlp:Status>%s</samlp:Response>`,
		sha256.Sum256([]byte(strings.Join(content, ""))), strings.Join(content, ""))
}

// Denied is the answer about somebody who may not sign in, such as after the account was
// deactivated.
func Denied() string {
	return `<samlp:Response xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" ID="_denied" Version="2.0"><samlp:Status><samlp:StatusCode Value="urn:oasis:names:tc:SAML:2.0:status:Responder"><samlp:StatusCode Value="urn:oasis:names:tc:SAML:2.0:status:RequestDenied"/></samlp:StatusCode></samlp:Status></samlp:Response>`
}

// Encode returns the value of the form field SAMLResponse.
func Encode(response string) string { return base64.StdEncoding.EncodeToString([]byte(response)) }

func escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}
