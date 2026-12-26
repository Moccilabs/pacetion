//go:build !devkeys

package billing

import (
	"strings"
	"testing"
)

// Everyone can make a payment of the fake provider, so an official build must not have it.
func TestOfficialBuildHasNoFakeProvider(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"fake", ""} {
		if _, err := Open(name, "secret"); err == nil || !strings.Contains(err.Error(), "this build knows none yet") {
			t.Errorf("%q: %v", name, err)
		}
		if _, err := OpenSubscriptions(name, Connection{}); err == nil || !strings.Contains(err.Error(), "this build knows none yet") {
			t.Errorf("subscriptions with %q: %v", name, err)
		}
	}
}
