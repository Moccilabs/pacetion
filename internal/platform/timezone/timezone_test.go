package timezone

import "testing"

func TestValid(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"Asia/Jakarta": true, "UTC": true, "America/Argentina/Buenos_Aires": true, "Etc/GMT+7": true,
		"Asia/Calcutta": true, // an old name that browsers still report
		"":              false, "Local": false, "Factory": false, "localtime": false, "posix/UTC": false, "right/UTC": false,
		"Asia/Atlantis": false, "GMT+7": false, "Asia": false, "../UTC": false, "Asia/../UTC": false, "Asia/Jakarta\x00": false,
	} {
		if got := Valid(name); got != want {
			t.Errorf("Valid(%q) = %v, want %v", name, got, want)
		}
	}
}
