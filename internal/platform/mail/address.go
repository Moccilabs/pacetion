package mail

import (
	netmail "net/mail"
	"strings"
)

// NormalizeAddress returns the form in which addresses are stored and compared.
func NormalizeAddress(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// ParseAddress normalizes a bare address. It refuses "Name <address>".
func ParseAddress(s string) (string, bool) {
	address := NormalizeAddress(s)
	parsed, err := netmail.ParseAddress(address)
	return address, err == nil && parsed.Address == address
}
