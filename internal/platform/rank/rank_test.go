package rank

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func TestBetween(t *testing.T) {
	for _, tc := range []struct{ low, high, want string }{
		{"", "", "a0"},
		{"a0", "", "a1"},
		{"a9", "", "aA"},
		{"az", "", "b00"},
		{"bzz", "", "c000"},
		{"", "a0", "Zz"},
		{"", "Z0", "Yzz"},
		{"Zz", "", "a0"},
		{"a0", "a1", "a0V"},
		{"a0V", "a1", "a0l"},
		{"a0", "a0V", "a0G"},
		{"Zz", "a1", "a0"},
		{"a0", "a0G", "a08"},
		{"a1", "a2", "a1V"},
		{"", "a0V", "a0"},
		{"z" + strings.Repeat("z", 26), "", "z" + strings.Repeat("z", 26) + "V"},
		{"", smallest + "V", smallest + "G"},
		{"", "A" + strings.Repeat("0", 25) + "1", smallest + "V"},
	} {
		got, err := Between(tc.low, tc.high)
		if err != nil || got != tc.want {
			t.Errorf("Between(%q, %q) = %q, %v, want %q", tc.low, tc.high, got, err, tc.want)
		}
	}
	for _, tc := range [][2]string{{"a1", "a0"}, {"a0", "a0"}, {"a", ""}, {"a0 ", ""}, {"a00", ""}, {"", "0"}, {smallest, ""}, {"é0", ""}} {
		if got, err := Between(tc[0], tc[1]); err == nil {
			t.Errorf("Between(%q, %q) = %q, want an error", tc[0], tc[1], got)
		}
	}
}

// However often things move, there is room, and the order stays.
func TestBetweenAnywhere(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	ranks := []string{}
	for range 5_000 {
		n := random.IntN(len(ranks) + 1)
		var low, high string
		if n > 0 {
			low = ranks[n-1]
		}
		if n < len(ranks) {
			high = ranks[n]
		}
		got, err := Between(low, high)
		if err != nil || got <= low || high != "" && got >= high {
			t.Fatalf("Between(%q, %q) = %q, %v", low, high, got, err)
		}
		ranks = slices.Insert(ranks, n, got)
	}
}

func TestTheEndStaysShort(t *testing.T) {
	last := ""
	for range 100_000 {
		next, err := Between(last, "")
		if err != nil || next <= last {
			t.Fatalf("after %q comes %q, %v", last, next, err)
		}
		last = next
	}
	if len(last) > 5 {
		t.Errorf("the rank of the 100,000th thing is %q", last)
	}
}
