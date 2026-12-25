package license

import (
	"crypto/ed25519"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Signer makes license keys for the code that sells them. It holds the private key of the
// product owner.
type Signer struct{ private ed25519.PrivateKey }

// OpenSigner reads the private key from a file that nobody else can read. It refuses one whose
// license keys this build would not accept, because then no customer could use them.
func OpenSigner(path string) (Signer, error) {
	private, err := readPrivateKey(path)
	if err != nil {
		return Signer{}, fmt.Errorf("read the private key: %w", err)
	}
	if id := keyID(private.Public().(ed25519.PublicKey)); Keys()[id] == nil {
		return Signer{}, fmt.Errorf("Pacetion does not accept what the private key in %s signs: add its public key %s to officialKeys in ee/license/keys.go, and release a new version", path, id)
	}
	return Signer{private}, nil
}

// Sign returns the key for a license.
func (s Signer) Sign(l License) (string, error) { return sign(l, s.private) }

// NextEnd returns the last moment of a license that is paid for one more year, which begins at
// the end before, or now if that is over or there is none.
func NextEnd(now, before time.Time) time.Time {
	if before.Before(now) {
		before = now
	}
	return lastMoment(before.UTC().AddDate(1, 0, 0))
}

func lastMoment(day time.Time) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), 23, 59, 59, 0, time.UTC)
}

// CleanHolder makes a name that a buyer typed fit into a license.
func CleanHolder(name string) string {
	runes := []rune(OneLine(name))
	return strings.TrimSpace(string(runes[:min(len(runes), maxHolder)]))
}

// OneLine removes line breaks and invisible characters from what a buyer typed.
func OneLine(text string) string {
	text = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, ""))
	return strings.Join(strings.Fields(text), " ")
}

// FormatDate writes a date like the web app does.
func FormatDate(t time.Time) string { return t.UTC().Format("2 Jan 2006") }
