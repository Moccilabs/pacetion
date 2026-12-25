package saml

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/beevik/etree"
	"github.com/crewjam/saml"
	xrv "github.com/mattermost/xml-roundtrip-validator"
	dsig "github.com/russellhaering/goxmldsig"
	"github.com/russellhaering/goxmldsig/etreeutils"
)

const (
	nsAssertion = "urn:oasis:names:tc:SAML:2.0:assertion"
	nsProtocol  = "urn:oasis:names:tc:SAML:2.0:protocol"
	nsSignature = "http://www.w3.org/2000/09/xmldsig#"

	bearer           = "urn:oasis:names:tc:SAML:2.0:cm:bearer"
	formatPersistent = "urn:oasis:names:tc:SAML:2.0:nameid-format:persistent"
	formatEmail      = "urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress"

	excC14N   = "http://www.w3.org/2001/10/xml-exc-c14n#"
	enveloped = "http://www.w3.org/2000/09/xmldsig#enveloped-signature"

	// clockSkew is how far the clocks of the two servers may differ.
	clockSkew = 2 * time.Minute

	maxAnswer  = 512 << 10 // bytes
	maxSubject = 256       // characters, as in the standard for persistent IDs
	maxShown   = 300       // characters of something that an admin sees in the result of a test
)

// Methods that count as strong enough. SHA-1 and HMAC are not among them: collisions of SHA-1 can
// be bought, and an HMAC could be made with the public key by anyone. ECDSA is missing because goxmldsig
// expects its signatures in another format than the one of the standard.
var (
	signatureMethods = []string{
		"http://www.w3.org/2001/04/xmldsig-more#rsa-sha256", "http://www.w3.org/2001/04/xmldsig-more#rsa-sha384", "http://www.w3.org/2001/04/xmldsig-more#rsa-sha512",
	}
	digestMethods = []string{
		"http://www.w3.org/2001/04/xmlenc#sha256", "http://www.w3.org/2001/04/xmldsig-more#sha384", "http://www.w3.org/2001/04/xmlenc#sha512",
	}
)

// refusal says why an answer does not count. Code goes to the log. Text is for the admin who tests
// the connection; people who sign in only learn that it did not work.
type refusal struct {
	Code string
	Text string
}

func (r *refusal) Error() string { return "refused SAML answer: " + r.Code }

func refuse(code, text string) *refusal { return &refusal{Code: code, Text: text} }

const (
	// codeDenied means that the identity provider answered, and said no.
	codeDenied = "denied"

	textForged  = "The answer looks as if somebody has changed it on the way. Pacetion only accepts answers exactly as the identity provider signed them."
	textMethods = "The answer is signed with a method that Pacetion does not accept. Choose RSA with SHA-256 at your identity provider, then test again."
)

// expected is what an answer has to fit to.
type expected struct {
	Provider  identityProvider
	RequestID string
	EntityID  string // of Pacetion
	ACS       string
	// IDAttribute names the attribute that identifies a person, or is empty for the NameID.
	IDAttribute string
	Now         time.Time
}

// person is what an answer proves.
type person struct {
	Subject string
	Email   string
	Name    string
	// AssertionID names the assertion until Expires, and is refused when it comes a second time.
	AssertionID string
	Expires     time.Time
}

// assertionHash identifies an assertion among all that were used.
func assertionHash(issuer, id string) []byte {
	sum := sha256.Sum256([]byte(issuer + "\x00" + id))
	return sum[:]
}

// checkAnswer reads the form field SAMLResponse. Exactly one element in it counts: an assertion
// that is signed itself. Everything is read from the bytes that the signature check returns, and
// nothing from the text that came in. The error is a refusal. The person is not empty when only
// the ID of the person is missing, so that a test can show the rest.
func checkAnswer(encoded string, want expected) (person, error) {
	doc, err := parseAnswer(encoded)
	if err != nil {
		return person{}, err
	}
	assertion, err := onlyAssertion(doc.Root())
	if err != nil {
		return person{}, err
	}
	if err := checkSignatureShape(assertion); err != nil {
		return person{}, err
	}
	signed, err := verifySignature(assertion, want.Provider.Certificates, want.Now)
	if err != nil {
		return person{}, err
	}
	return readAssertion(signed, want)
}

func parseAnswer(encoded string) (*etree.Document, error) {
	unreadable := refuse("unreadable", "The answer is not a SAML response that Pacetion can read.")
	if len(encoded) > base64.StdEncoding.EncodedLen(maxAnswer) {
		return nil, unreadable
	}
	raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(encoded), ""))
	if err != nil || len(raw) == 0 {
		return nil, unreadable
	}
	// Go's XML parser reads some texts differently a second time. Such a text could mean one thing
	// to the signature check and another one afterwards.
	if err := xrv.Validate(bytes.NewReader(raw)); err != nil {
		return nil, refuse("ambiguous_xml", textForged)
	}
	doc := etree.NewDocument()
	if err := doc.ReadFromBytes(raw); err != nil || doc.Root() == nil {
		return nil, unreadable
	}
	for _, token := range doc.Child {
		if _, ok := token.(*etree.Directive); ok { // a DOCTYPE
			return nil, refuse("doctype", textForged)
		}
	}
	if root := doc.Root(); root.Tag != "Response" || root.NamespaceURI() != nsProtocol {
		return nil, unreadable
	}
	return doc, nil
}

// onlyAssertion returns the assertion of a response. A response with anything that could be taken
// for a second one is refused, wherever it is: attacks with moved signatures need two.
func onlyAssertion(response *etree.Element) (*etree.Element, error) {
	var assertions []*etree.Element
	encrypted := false
	ids := map[string]bool{}
	var walk func(e *etree.Element) error
	walk = func(e *etree.Element) error {
		switch e.Tag { // in any namespace
		case "Assertion":
			assertions = append(assertions, e)
		case "EncryptedAssertion":
			encrypted = true
		}
		for _, attribute := range e.Attr {
			if strings.EqualFold(attribute.Key, "ID") && attribute.Space != "xmlns" {
				if ids[attribute.Value] {
					return refuse("duplicate_id", textForged)
				}
				ids[attribute.Value] = true
			}
		}
		for _, child := range e.ChildElements() {
			if err := walk(child); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(response); err != nil {
		return nil, err
	}
	switch {
	case encrypted:
		return nil, refuse("encrypted", "The answer is encrypted, which Pacetion does not support. Turn off encryption of assertions at your identity provider, then test again.")
	case len(assertions) == 0:
		// Nobody has signed this, but it can only lead to a refusal.
		return nil, refuse(codeDenied, "Your identity provider did not let this person in. "+statusText(response))
	case len(assertions) > 1:
		return nil, refuse("several_assertions", textForged)
	}
	if a := assertions[0]; a.Parent() != response || a.NamespaceURI() != nsAssertion {
		return nil, refuse("misplaced_assertion", textForged)
	}
	return assertions[0], nil
}

func statusText(response *etree.Element) string {
	var codes []string
	for e := child(response, nsProtocol, "Status"); e != nil; {
		if e = child(e, nsProtocol, "StatusCode"); e != nil {
			value := e.SelectAttrValue("Value", "")
			codes = append(codes, value[strings.LastIndex(value, ":")+1:])
		}
	}
	if len(codes) == 0 {
		return "Look for the reason in its log."
	}
	return "The reason that it gives is " + shorten(strings.Join(codes, ", ")) + "."
}

// checkSignatureShape makes sure that the signature is of the plain kind that all identity
// providers make: one, directly in the assertion, over exactly this assertion.
func checkSignatureShape(assertion *etree.Element) error {
	var signatures []*etree.Element
	plain := true
	var walk func(e *etree.Element)
	walk = func(e *etree.Element) {
		if e.Tag == "Signature" {
			signatures = append(signatures, e)
		}
		for _, token := range e.Child {
			switch t := token.(type) {
			case *etree.Element:
				walk(t)
			case *etree.CharData:
			default: // a comment would be left out by the signature, but can split a name in two
				plain = false
			}
		}
	}
	walk(assertion)
	if !plain {
		return refuse("comment", textForged)
	}
	if len(signatures) == 0 {
		if child(assertion.Parent(), nsSignature, "Signature") != nil {
			return refuse("assertion_not_signed", "Only the response is signed, not the assertion in it. Turn on signing of assertions at your identity provider, then test again.")
		}
		return refuse("not_signed", "The answer is not signed. Turn on signing of assertions at your identity provider, then test again.")
	}
	signature := signatures[0]
	if len(signatures) > 1 || signature.Parent() != assertion || signature.NamespaceURI() != nsSignature {
		return refuse("misplaced_signature", textForged)
	}

	info, err := only(signature, nsSignature, "SignedInfo")
	if err != nil {
		return err
	}
	canonical, err := only(info, nsSignature, "CanonicalizationMethod")
	if err != nil {
		return err
	}
	method, err := only(info, nsSignature, "SignatureMethod")
	if err != nil {
		return err
	}
	reference, err := only(info, nsSignature, "Reference")
	if err != nil {
		return err
	}
	digest, err := only(reference, nsSignature, "DigestMethod")
	if err != nil {
		return err
	}
	if algorithm(canonical) != excC14N || !slices.Contains(signatureMethods, algorithm(method)) || !slices.Contains(digestMethods, algorithm(digest)) {
		return refuse("weak_method", textMethods)
	}
	id := assertion.SelectAttrValue("ID", "")
	if id == "" || reference.SelectAttrValue("URI", "") != "#"+id {
		return refuse("other_reference", textForged)
	}
	transforms, err := only(reference, nsSignature, "Transforms")
	if err != nil {
		return err
	}
	var steps []string
	for _, transform := range transforms.ChildElements() {
		steps = append(steps, algorithm(transform))
	}
	if !slices.Equal(steps, []string{enveloped, excC14N}) && !slices.Equal(steps, []string{enveloped}) {
		return refuse("other_transform", textForged)
	}
	return nil
}

func algorithm(e *etree.Element) string { return e.SelectAttrValue("Algorithm", "") }

// verifySignature returns the assertion as it was signed, parsed again from the bytes that the
// signature covers. It believes only the certificates from the metadata, and not the one that comes
// with the answer.
func verifySignature(assertion *etree.Element, certificates []*x509.Certificate, now time.Time) (*etree.Element, error) {
	parents, err := etreeutils.NSBuildParentContext(assertion)
	if err != nil {
		return nil, refuse("ambiguous_xml", textForged)
	}
	detached, err := etreeutils.NSDetatch(parents, assertion)
	if err != nil {
		return nil, refuse("ambiguous_xml", textForged)
	}
	signature := child(detached, nsSignature, "Signature")
	for _, info := range children(signature, nsSignature, "KeyInfo") {
		signature.RemoveChild(info)
	}
	expired := false
	for _, certificate := range certificates {
		if now.After(certificate.NotAfter) || now.Before(certificate.NotBefore) {
			expired = expired || now.After(certificate.NotAfter)
			continue
		}
		check := dsig.NewDefaultValidationContext(&dsig.MemoryX509CertificateStore{Roots: []*x509.Certificate{certificate}})
		check.IdAttribute = "ID"
		check.Clock = dsig.NewFakeClockAt(now)
		if signed, err := check.Validate(detached.Copy()); err == nil {
			return signed, nil
		}
	}
	if expired {
		return nil, refuse("certificate_expired", "The certificate of your identity provider has expired. Paste its current metadata, then test again.")
	}
	return nil, refuse("wrong_signature", "The signature does not fit the certificate in the metadata. Paste the current metadata of your identity provider, then test again.")
}

// readAssertion checks who and what a signed assertion is for.
func readAssertion(assertion *etree.Element, want expected) (person, error) {
	if assertion.Tag != "Assertion" || assertion.NamespaceURI() != nsAssertion {
		return person{}, refuse("misplaced_assertion", textForged)
	}
	issuer, err := only(assertion, nsAssertion, "Issuer")
	if err != nil {
		return person{}, err
	}
	if from := strings.TrimSpace(issuer.Text()); from != want.Provider.EntityID {
		return person{}, refuse("wrong_issuer", fmt.Sprintf("The answer comes from %s, and the metadata is from %s. Paste the metadata of the one that you use.", shorten(from), shorten(want.Provider.EntityID)))
	}
	if err := checkConditions(assertion, want); err != nil {
		return person{}, err
	}
	subject, err := only(assertion, nsAssertion, "Subject")
	if err != nil {
		return person{}, err
	}
	expires, err := checkConfirmation(subject, want)
	if err != nil {
		return person{}, err
	}
	if child(assertion, nsAssertion, "AuthnStatement") == nil {
		return person{}, refuse("no_sign_in", "The answer does not say that the person has signed in.")
	}
	who, err := readPerson(assertion, subject, want.IDAttribute)
	who.AssertionID, who.Expires = assertion.SelectAttrValue("ID", ""), expires
	return who, err
}

func checkConditions(assertion *etree.Element, want expected) error {
	conditions, err := only(assertion, nsAssertion, "Conditions")
	if err != nil {
		return err
	}
	if err := checkTime(conditions, want.Now); err != nil {
		return err
	}
	restrictions := children(conditions, nsAssertion, "AudienceRestriction")
	if len(restrictions) == 0 {
		return refuse("no_audience", "The answer does not say who it is meant for. Enter the Entity ID from step 1 at your identity provider, then test again.")
	}
	for _, restriction := range restrictions { // each of them has to allow it
		var audiences []string
		for _, audience := range children(restriction, nsAssertion, "Audience") {
			audiences = append(audiences, strings.TrimSpace(audience.Text()))
		}
		if !slices.Contains(audiences, want.EntityID) {
			return refuse("wrong_audience", fmt.Sprintf("The answer is meant for another address: %s. Enter the Entity ID from step 1 at your identity provider, then test again.",
				shorten(strings.Join(audiences, ", "))))
		}
	}
	return nil
}

// checkConfirmation finds the statement that whoever brings the assertion to this address, as the
// answer to this request, is the person. It returns when that ends.
func checkConfirmation(subject *etree.Element, want expected) (time.Time, error) {
	var problem error = refuse("no_confirmation", "The answer does not say that it is meant for signing in with a browser.")
	for _, confirmation := range children(subject, nsAssertion, "SubjectConfirmation") {
		if confirmation.SelectAttrValue("Method", "") != bearer {
			continue
		}
		data, err := only(confirmation, nsAssertion, "SubjectConfirmationData")
		if err != nil {
			problem = err
			continue
		}
		if recipient := data.SelectAttrValue("Recipient", ""); recipient != want.ACS {
			problem = refuse("wrong_recipient", fmt.Sprintf("The answer was sent for another address: %s. Enter the sign-in URL (ACS) from step 1 at your identity provider, then test again.", shorten(recipient)))
			continue
		}
		if data.SelectAttrValue("InResponseTo", "") != want.RequestID {
			problem = refuse("other_request", "The answer belongs to another sign-in. Test again, and start from Pacetion.")
			continue
		}
		expires, ok := parseTime(data.SelectAttrValue("NotOnOrAfter", ""))
		if !ok {
			problem = refuse("no_expiry", "The answer does not say how long it is valid.")
			continue
		}
		if err := checkTime(data, want.Now); err != nil {
			problem = err
			continue
		}
		return expires.Add(clockSkew), nil
	}
	return time.Time{}, problem
}

// checkTime compares NotBefore and NotOnOrAfter, both of which may be missing, with the time.
func checkTime(e *etree.Element, now time.Time) *refusal {
	const text = "The answer is not valid at this time. Check the clocks of this server and of your identity provider, then test again."
	if value := e.SelectAttrValue("NotBefore", ""); value != "" {
		if start, ok := parseTime(value); !ok || now.Add(clockSkew).Before(start) {
			return refuse("too_early", text)
		}
	}
	if value := e.SelectAttrValue("NotOnOrAfter", ""); value != "" {
		if end, ok := parseTime(value); !ok || !now.Add(-clockSkew).Before(end) {
			return refuse("too_late", text)
		}
	}
	return nil
}

func parseTime(value string) (time.Time, bool) {
	var t saml.RelaxedTime
	err := t.UnmarshalText([]byte(value))
	return time.Time(t), err == nil && value != ""
}

// Names under which identity providers send the address and the name, best first. They are compared
// without regard to case.
var (
	emailAttributes = []string{
		"email", "mail", "emailaddress", "user.email", "email_address",
		"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress", "urn:oid:0.9.2342.19200300.100.1.3", "urn:oid:1.2.840.113549.1.9.1",
	}
	nameAttributes = []string{
		"displayname", "name", "fullname", "user.displayname", "cn",
		"http://schemas.microsoft.com/identity/claims/displayname", "urn:oid:2.16.840.1.113730.3.1.241", "urn:oid:2.5.4.3",
	}
	givenNameAttributes = []string{
		"givenname", "firstname", "first_name", "user.firstname",
		"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/givenname", "urn:oid:2.5.4.42",
	}
	surnameAttributes = []string{
		"surname", "lastname", "last_name", "sn", "user.lastname",
		"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/surname", "urn:oid:2.5.4.4",
	}
)

func readPerson(assertion, subject *etree.Element, idAttribute string) (person, error) {
	nameID, err := only(subject, nsAssertion, "NameID")
	if err != nil {
		return person{}, err
	}
	attributes := map[string][]string{}
	for _, statement := range children(assertion, nsAssertion, "AttributeStatement") {
		for _, attribute := range children(statement, nsAssertion, "Attribute") {
			var values []string
			for _, value := range children(attribute, nsAssertion, "AttributeValue") {
				values = append(values, strings.TrimSpace(value.Text()))
			}
			name := attribute.SelectAttrValue("Name", "")
			attributes[name] = append(attributes[name], values...)
		}
	}
	find := func(names []string) string {
		for _, want := range names {
			for name, values := range attributes {
				if strings.EqualFold(name, want) && len(values) > 0 && values[0] != "" {
					return values[0]
				}
			}
		}
		return ""
	}
	who := person{Email: find(emailAttributes), Name: find(nameAttributes)}
	format, value := nameID.SelectAttrValue("Format", ""), strings.TrimSpace(nameID.Text())
	if who.Email == "" && format == formatEmail {
		who.Email = value
	}
	if who.Name == "" {
		who.Name = strings.TrimSpace(find(givenNameAttributes) + " " + find(surnameAttributes))
	}

	if idAttribute == "" {
		if format != formatPersistent {
			return who, refuse(codeNoPersistentID, "The answer has no ID that stays the same for a person. Choose the NameID format \"persistent\" at your identity provider, or enter the name of an attribute with such an ID below, then test again.")
		}
		who.Subject = value
	} else {
		values := attributes[idAttribute]
		if len(values) != 1 {
			return who, refuse("no_id_attribute", fmt.Sprintf("The answer needs exactly one value for the attribute %s, and has %d. Check its name, then test again.", shorten(idAttribute), len(values)))
		}
		who.Subject = values[0]
	}
	if who.Subject == "" || len([]rune(who.Subject)) > maxSubject {
		who.Subject = ""
		return who, refuse("no_id", "The ID of the person is empty or too long.")
	}
	return who, nil
}

const codeNoPersistentID = "no_persistent_id"

// child returns the first child element with the name, or nil.
func child(parent *etree.Element, namespace, tag string) *etree.Element {
	if found := children(parent, namespace, tag); len(found) > 0 {
		return found[0]
	}
	return nil
}

func children(parent *etree.Element, namespace, tag string) []*etree.Element {
	var found []*etree.Element
	for _, e := range parent.ChildElements() {
		if e.Tag == tag && e.NamespaceURI() == namespace {
			found = append(found, e)
		}
	}
	return found
}

// only returns the one child element with the name. Where the standard allows one, a second could
// make two parts of a program read different things.
func only(parent *etree.Element, namespace, tag string) (*etree.Element, error) {
	found := children(parent, namespace, tag)
	if len(found) != 1 {
		return nil, refuse("bad_structure", fmt.Sprintf("The answer is not complete: it has %d elements %s where there has to be one.", len(found), tag))
	}
	return found[0], nil
}

func shorten(s string) string {
	s = strings.ToValidUTF8(s, "")
	if runes := []rune(s); len(runes) > maxShown {
		return string(runes[:maxShown]) + "…"
	}
	return s
}
