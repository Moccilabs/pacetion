//go:build !devkeys

package license

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// testPrivateKey copies the test key to a place where only this user can read it.
func testPrivateKey(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile("testdata/test-private-key.pem")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "key.pem")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// E14-REQ-01: everyone can sign with the test key, so an official build must refuse it.
func TestOfficialBuildRefusesTheTestKey(t *testing.T) {
	t.Parallel()
	private, err := readPrivateKey(testPrivateKey(t))
	if err != nil {
		t.Fatal(err)
	}
	l := sample()
	l.Ends = time.Now().AddDate(1, 0, 0)
	wantRefused(t, "the test key", mustSign(t, l, private), Keys(), "license_key_unknown_signer")
	if AcceptsTestKeys || len(testKeys) != 0 {
		t.Error("this build has test keys")
	}
}
