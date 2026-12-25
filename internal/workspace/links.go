package workspace

import (
	"net/url"

	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/signedid"
)

// linkKind is both the purpose of a token and the first part of its web address.
type linkKind string

const (
	inviteLink linkKind = "invite" // for one address, works once
	joinLink   linkKind = "join"   // for anyone, until it expires or is reset
)

// Links builds and reads the links that let people join a workspace. A token contains
// the workspace ID, so that looking it up already runs inside that workspace.
type Links struct {
	signer  *signedid.Signer
	baseURL *url.URL
}

// NewLinks returns links to the web app at baseURL.
func NewLinks(signer *signedid.Signer, baseURL *url.URL) *Links {
	return &Links{signer: signer, baseURL: baseURL}
}

type linkTarget struct {
	kind            linkKind
	workspaceID, id uuid.UUID
}

func (l *Links) token(t linkTarget) string {
	return l.signer.Token(string(t.kind), t.workspaceID, t.id)
}

func (l *Links) url(t linkTarget) string {
	return l.baseURL.JoinPath(string(t.kind), l.token(t)).String()
}

func (l *Links) parse(token string) (linkTarget, bool) {
	for _, kind := range []linkKind{inviteLink, joinLink} {
		if ids, ok := l.signer.Parse(string(kind), token, 2); ok {
			return linkTarget{kind: kind, workspaceID: ids[0], id: ids[1]}, true
		}
	}
	return linkTarget{}, false
}
