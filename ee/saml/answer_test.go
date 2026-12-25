package saml

import (
	"crypto"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Moccilabs/pacetion/ee/saml/samltest"
)

const (
	testEntityID = "https://pacetion.example.com/saml"
	testACS      = "https://pacetion.example.com/api/v1/auth/saml/acs"
	testIssuer   = "https://idp.example.com/metadata"
)

// scene is a sign-in at an identity provider that has just been answered.
type scene struct {
	idp     *samltest.IdP
	request samltest.Request
	want    expected
	answer  samltest.Answer // a valid one
}

func newScene(t *testing.T) scene {
	t.Helper()
	idp := samltest.New(testIssuer)
	provider, err := parseMetadata([]byte(idp.Metadata()), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	request := samltest.Request{ID: "id-1234567890", Issuer: testEntityID, ACS: testACS}
	return scene{
		idp: idp, request: request, answer: idp.Answer(request, "u-1001", "maya@acme.com", "Maya Lin"),
		want: expected{Provider: provider, RequestID: request.ID, EntityID: testEntityID, ACS: testACS, Now: time.Now()},
	}
}

// accept makes sure that a test starts from an answer that would be good without the change.
func (s scene) accept(t *testing.T, response string) person {
	t.Helper()
	who, err := checkAnswer(samltest.Encode(response), s.want)
	if err != nil {
		t.Fatalf("a valid answer was refused: %v", err)
	}
	return who
}

func (s scene) refuse(t *testing.T, response, code string) {
	t.Helper()
	who, err := checkAnswer(samltest.Encode(response), s.want)
	var no *refusal
	if !errors.As(err, &no) {
		t.Fatalf("accepted as %+v, %v", who, err)
	}
	if no.Code != code {
		t.Errorf("refused with %s, want %s", no.Code, code)
	}
	if no.Text == "" {
		t.Error("the refusal has no explanation")
	}
}

// valid checks the starting point and returns it.
func (s scene) valid(t *testing.T) string {
	t.Helper()
	response := samltest.Response(s.idp.Sign(s.answer))
	if who := s.accept(t, response); who.Subject != "u-1001" || who.Email != "maya@acme.com" || who.Name != "Maya Lin" {
		t.Fatalf("read %+v", who)
	}
	return response
}

// The tests from here on are the rows of E15-REQ-05: each starts with a valid answer and changes
// one thing.

func TestNoSignature(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.valid(t)
	s.refuse(t, samltest.Response(s.answer.Unsigned()), "not_signed")
}

func TestOnlyResponseSigned(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.valid(t)
	response := samltest.Response(s.answer.Unsigned())
	id := between(response, `ID="`, `"`)
	signature := s.idp.Signature(response, s.answer, id)
	s.refuse(t, strings.Replace(response, "<samlp:Status>", signature+"<samlp:Status>", 1), "assertion_not_signed")
}

func TestSecondAssertionSigned(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.valid(t)
	forged := s.answer
	forged.ID, forged.NameID = "_forged", "u-1"
	signed := s.idp.Sign(s.answer)
	s.refuse(t, samltest.Response(forged.Unsigned(), signed), "several_assertions")
	s.refuse(t, samltest.Response(signed, forged.Unsigned()), "several_assertions")
}

// The eight ways to move a signed element that Somorovsky and others describe in "On Breaking
// SAML: Be Whoever You Want to Be" (2012), as their tools number them.
func TestWrapped(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.valid(t)
	signed := s.idp.Sign(s.answer)
	signature := "<ds:Signature" + between(signed, "<ds:Signature", "</ds:Signature>") + "</ds:Signature>"
	bare := s.answer.Unsigned()
	evil := s.answer
	evil.NameID = "u-1"
	sameID := evil.Unsigned()
	evil.ID = "_evil"
	otherID := evil.Unsigned()
	inside := func(outer, inner string) string { // as the last child
		return strings.TrimSuffix(outer, "</saml:Assertion>") + inner + "</saml:Assertion>"
	}
	wrapped := func(inner string) string {
		return strings.Replace(signature, "</ds:Signature>", "<ds:Object>"+inner+"</ds:Object></ds:Signature>", 1)
	}
	first := func(assertion, inner string) string { // after the issuer, where a signature goes
		return strings.Replace(assertion, "</saml:Issuer>", "</saml:Issuer>"+inner, 1)
	}
	response := samltest.Response(bare)
	responseSignature := s.idp.Signature(response, s.answer, between(response, `ID="`, `"`))
	for name, tc := range map[string]struct{ response, code string }{
		"XSW1: response in its signature":                 {samltest.Response(sameID, strings.Replace(responseSignature, "</ds:Signature>", "<ds:Object>"+response+"</ds:Object></ds:Signature>", 1)), "duplicate_id"},
		"XSW2: response next to its signature":            {samltest.Response(sameID, responseSignature, response), "duplicate_id"},
		"XSW3: forged assertion before the signed one":    {samltest.Response(otherID, signed), "several_assertions"},
		"XSW4: signed assertion in the forged one":        {samltest.Response(inside(otherID, signed)), "several_assertions"},
		"XSW5: signature in the forged one":               {samltest.Response(first(otherID, signature), bare), "several_assertions"},
		"XSW6: signed assertion in the signature":         {samltest.Response(first(otherID, wrapped(bare))), "several_assertions"},
		"XSW7: forged assertion in extensions":            {samltest.Response("<samlp:Extensions>"+otherID+"</samlp:Extensions>", signed), "several_assertions"},
		"XSW8: signed assertion in an object":             {samltest.Response(first(sameID, wrapped(bare))), "duplicate_id"},
		"signature without its assertion":                 {samltest.Response(first(otherID, signature)), "other_reference"},
		"assertion only in extensions":                    {samltest.Response("<samlp:Extensions>" + signed + "</samlp:Extensions>"), "misplaced_assertion"},
		"forged one in another namespace":                 {samltest.Response(strings.ReplaceAll(otherID, "urn:oasis:names:tc:SAML:2.0:assertion", "urn:x"), signed), "several_assertions"},
		"two signatures":                                  {samltest.Response(first(signed, signature)), "misplaced_signature"},
		"signature deeper in the assertion":               {samltest.Response(strings.Replace(bare, "<saml:AttributeStatement>", "<saml:AttributeStatement>"+signature, 1)), "misplaced_signature"},
		"signed as a whole, then changed":                 {samltest.Response(strings.Replace(signed, "u-1001", "u-1", 1)), "wrong_signature"},
		"assertion of one person with a signature of all": {samltest.Response(first(sameID, signature)), "wrong_signature"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s.refuse(t, tc.response, tc.code)
		})
	}
}

// CVE-2017-11427 and its relatives: a signature ignores comments, and a program that reads only the
// text before one gets another name.
func TestCommentInName(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.answer.NameID = "u-1001.evil"
	response := samltest.Response(s.idp.Sign(s.answer))
	if who := s.accept(t, response); who.Subject != "u-1001.evil" {
		t.Fatalf("read %+v", who)
	}
	s.refuse(t, strings.Replace(response, "u-1001.evil", "u-1001<!---->.evil", 1), "comment")
	s.refuse(t, strings.Replace(response, "maya@acme.com", "maya@<!-- x -->acme.com", 1), "comment")
	s.refuse(t, strings.Replace(response, "u-1001.evil", "u-1001<?x?>.evil", 1), "comment")
}

func TestWeakMethods(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.valid(t)
	const sha1Digest, sha1Signature = "http://www.w3.org/2000/09/xmldsig#sha1", "http://www.w3.org/2000/09/xmldsig#rsa-sha1"
	weak := s.answer
	weak.Hash, weak.DigestMethod, weak.SignatureMethod = crypto.SHA1, sha1Digest, sha1Signature
	s.refuse(t, samltest.Response(s.idp.Sign(weak)), "weak_method")

	weak = s.answer
	weak.DigestMethod = sha1Digest
	s.refuse(t, samltest.Response(s.idp.Sign(weak)), "weak_method")

	weak = s.answer
	weak.SignatureMethod = "http://www.w3.org/2000/09/xmldsig#hmac-sha1"
	s.refuse(t, samltest.Response(s.idp.Sign(weak)), "weak_method")

	s.refuse(t, strings.Replace(samltest.Response(s.idp.Sign(s.answer)), `CanonicalizationMethod Algorithm="http://www.w3.org/2001/10/xml-exc-c14n#"`,
		`CanonicalizationMethod Algorithm="http://www.w3.org/2001/10/xml-exc-c14n#WithComments"`, 1), "weak_method")
	s.refuse(t, strings.Replace(samltest.Response(s.idp.Sign(s.answer)), `<ds:Transform Algorithm="http://www.w3.org/2001/10/xml-exc-c14n#">`,
		`<ds:Transform Algorithm="http://www.w3.org/TR/1999/REC-xslt-19991116">`, 1), "other_transform")
}

func TestWrongAudience(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.valid(t)
	s.answer.Audience = "https://old.acme.com/saml"
	s.refuse(t, samltest.Response(s.idp.Sign(s.answer)), "wrong_audience")
	_, err := checkAnswer(samltest.Encode(samltest.Response(s.idp.Sign(s.answer))), s.want)
	var no *refusal
	if errors.As(err, &no); no.Text != "The answer is meant for another address: https://old.acme.com/saml. Enter the Entity ID from step 1 at your identity provider, then test again." {
		t.Errorf("the explanation is %q", no.Text)
	}
}

func TestWrongRecipient(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.valid(t)
	for _, recipient := range []string{"https://other.example.com/api/v1/auth/saml/acs", "", testACS + "/"} {
		s.answer.Recipient = recipient
		s.refuse(t, samltest.Response(s.idp.Sign(s.answer)), "wrong_recipient")
	}
}

func TestWrongTime(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.valid(t)
	now := s.want.Now
	for name, tc := range map[string]struct {
		change func(a *time.Time, b *time.Time, c *time.Time)
		code   string // empty when it is accepted
	}{
		"ended 110 seconds ago":       {func(_, end, _ *time.Time) { *end = now.Add(-110 * time.Second) }, ""},
		"ended 130 seconds ago":       {func(_, end, _ *time.Time) { *end = now.Add(-130 * time.Second) }, "too_late"},
		"starts in 110 seconds":       {func(start, _, _ *time.Time) { *start = now.Add(110 * time.Second) }, ""},
		"starts in 130 seconds":       {func(start, _, _ *time.Time) { *start = now.Add(130 * time.Second) }, "too_early"},
		"confirmation ended long ago": {func(_, _, confirm *time.Time) { *confirm = now.Add(-time.Hour) }, "too_late"},
		"confirmation ended just now": {func(_, _, confirm *time.Time) { *confirm = now.Add(-110 * time.Second) }, ""},
		"everything is from last year": {func(a, b, c *time.Time) {
			*a, *b, *c = now.AddDate(-1, 0, 0), now.AddDate(-1, 0, 1), now.AddDate(-1, 0, 1)
		}, "too_late"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			answer := s.answer
			tc.change(&answer.NotBefore, &answer.NotOnOrAfter, &answer.ConfirmUntil)
			if response := samltest.Response(s.idp.Sign(answer)); tc.code == "" {
				s.accept(t, response)
			} else {
				s.refuse(t, response, tc.code)
			}
		})
	}
}

func TestOtherRequest(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.valid(t)
	for _, id := range []string{"id-another", ""} {
		s.answer.InResponseTo = id
		s.refuse(t, samltest.Response(s.idp.Sign(s.answer)), "other_request")
	}
}

func TestOtherSigner(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.valid(t)
	// The answer brings the certificate of the attacker along, which must not count.
	s.refuse(t, samltest.Response(samltest.NewOtherKey(testIssuer).Sign(s.answer)), "wrong_signature")
	other := s.answer
	other.Issuer = "https://evil.example.com"
	s.refuse(t, samltest.Response(s.idp.Sign(other)), "wrong_issuer")
}

func TestExpiredCertificate(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	response := s.valid(t)
	s.want.Now = time.Now().AddDate(2, 0, 0)
	s.refuse(t, response, "certificate_expired")
}

func TestUnreadable(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	valid := s.valid(t)
	for name, tc := range map[string]struct{ response, code string }{
		"empty":            {"", "unreadable"},
		"no XML":           {"hello", "unreadable"},
		"another document": {"<a/>", "unreadable"},
		"document type":    {`<!DOCTYPE x [<!ENTITY e "u-1">]>` + valid, "doctype"},
		"encrypted":        {samltest.Response("<saml:EncryptedAssertion xmlns:saml=\"urn:oasis:names:tc:SAML:2.0:assertion\"/>"), "encrypted"},
		"denied":           {samltest.Denied(), "denied"},
		"colon in a name":  {strings.Replace(valid, "<samlp:Status>", "<:Status>", 1), "unreadable"}, // CVE-2020-29511
		"too large":        {valid + strings.Repeat(" ", maxAnswer), "unreadable"},
		"attribute twice":  {strings.Replace(valid, `Version="2.0"`, `Version="2.0" x:ID="1" y:ID="1"`, 1), "duplicate_id"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s.refuse(t, tc.response, tc.code)
		})
	}
	if _, err := checkAnswer("%%%", s.want); err == nil {
		t.Error("accepted something that is not base64")
	}
	if !strings.Contains(statusOf(t, s), "Responder, RequestDenied") {
		t.Error("the refusal does not repeat the reason of the identity provider")
	}
}

func statusOf(t *testing.T, s scene) string {
	t.Helper()
	_, err := checkAnswer(samltest.Encode(samltest.Denied()), s.want)
	var no *refusal
	if !errors.As(err, &no) {
		t.Fatal(err)
	}
	return no.Text
}

func TestWhoItIs(t *testing.T) {
	t.Parallel()
	s := newScene(t)
	s.valid(t)

	byEmail := s.answer
	byEmail.NameIDFormat, byEmail.NameID = samltest.Email, "maya@acme.com"
	s.refuse(t, samltest.Response(s.idp.Sign(byEmail)), codeNoPersistentID)
	// The test page shows the rest all the same.
	if who, _ := checkAnswer(samltest.Encode(samltest.Response(s.idp.Sign(byEmail))), s.want); who.Email != "maya@acme.com" || who.Subject != "" {
		t.Errorf("read %+v", who)
	}

	s.want.IDAttribute = "employee"
	byEmail.Attributes = []samltest.Attribute{{Name: "employee", Value: "42"}, {Name: "firstName", Value: "Maya"}, {Name: "sn", Value: "Lin"}}
	if who := s.accept(t, samltest.Response(s.idp.Sign(byEmail))); who.Subject != "42" || who.Email != "maya@acme.com" || who.Name != "Maya Lin" {
		t.Errorf("read %+v", who)
	}
	twice := byEmail
	twice.Attributes = append(twice.Attributes, samltest.Attribute{Name: "employee", Value: "43"})
	s.refuse(t, samltest.Response(s.idp.Sign(twice)), "no_id_attribute")
	s.refuse(t, samltest.Response(s.idp.Sign(s.answer)), "no_id_attribute")

	s.want.IDAttribute = ""
	for _, id := range []string{"", " ", strings.Repeat("x", maxSubject+1)} {
		empty := s.answer
		empty.NameID = id
		s.refuse(t, samltest.Response(s.idp.Sign(empty)), "no_id")
	}
}

func between(s, start, end string) string {
	_, rest, _ := strings.Cut(s, start)
	found, _, _ := strings.Cut(rest, end)
	return found
}

func FuzzCheckAnswer(f *testing.F) {
	idp := samltest.New(testIssuer)
	provider, err := parseMetadata([]byte(idp.Metadata()), time.Now())
	if err != nil {
		f.Fatal(err)
	}
	answer := idp.Answer(samltest.Request{ID: "id-1", Issuer: testEntityID, ACS: testACS}, "u-1001", "maya@acme.com", "Maya Lin")
	f.Add(samltest.Response(idp.Sign(answer)))
	f.Add(samltest.Denied())
	f.Fuzz(func(t *testing.T, response string) {
		who, err := checkAnswer(samltest.Encode(response), expected{Provider: provider, RequestID: "id-1", EntityID: testEntityID, ACS: testACS, Now: time.Now()})
		if err == nil && (who.Subject != "u-1001" || who.Email != "maya@acme.com" || who.Name != "Maya Lin") {
			t.Errorf("accepted %+v", who)
		}
	})
}
