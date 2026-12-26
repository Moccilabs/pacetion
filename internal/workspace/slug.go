package workspace

import "regexp"

const (
	minSlugLength = 2
	maxSlugLength = 48
)

var slugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// A workspace lives at /{slug}, next to the pages of the app itself. These names
// are taken by such pages or kept free for later ones.
var reservedSlugs = map[string]bool{
	"about": true, "account": true, "admin": true, "api": true, "app": true, "assets": true,
	"auth": true, "billing": true, "blog": true, "changelog": true, "create-workspace": true,
	"dashboard": true, "docs": true, "error": true, "forgot-password": true, "health": true,
	"healthz": true, "help": true, "home": true, "invite": true, "invites": true, "join": true,
	"login": true, "logout": true, "new": true, "onboarding": true, "pacetion": true,
	"privacy": true, "profile": true, "register": true, "reset-password": true, "security": true,
	"settings": true, "setup": true, "sign-in": true, "sign-out": true, "sign-up": true,
	"static": true, "status": true, "support": true, "terms": true, "unsubscribe": true, "workspace": true,
	"workspaces": true, "www": true,
}

// slugReason says why a slug cannot be used.
type slugReason string

const (
	slugInvalid  slugReason = "invalid"
	slugReserved slugReason = "reserved"
	slugTaken    slugReason = "taken"
)

// checkSlug covers what can be known without the database.
func checkSlug(slug string) (reason slugReason, ok bool) {
	switch {
	case len(slug) < minSlugLength || len(slug) > maxSlugLength || !slugPattern.MatchString(slug):
		return slugInvalid, false
	case reservedSlugs[slug]:
		return slugReserved, false
	}
	return "", true
}
