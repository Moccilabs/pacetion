// Package rank makes the texts that keep things in an order that people choose. Between any
// two of them there is always room for another one, so moving a thing changes only its own
// rank. They sort byte by byte: columns need COLLATE "C".
//
// A rank is a number in base 62. Its first letter says how many digits stand before the
// point, so adding to the end makes ranks longer only logarithmically. This is the algorithm
// from https://observablehq.com/@dgreensp/implementing-fractional-indexing.
package rank

import (
	"errors"
	"fmt"
	"strings"
)

const (
	digits = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	first  = "a0"
)

// smallest is the lowest whole number. Nothing fits before it, so it is never a rank.
var smallest = "A" + strings.Repeat("0", 26)

var errOrder = errors.New("rank: the first rank has to be lower than the second")

// Between returns a rank after low and before high. An empty low stands for the start, an
// empty high for the end. Things with the same rank have no room between them.
func Between(low, high string) (string, error) {
	for _, r := range []string{low, high} {
		if r != "" && !valid(r) {
			return "", fmt.Errorf("rank: %q is not a rank", r)
		}
	}
	if low != "" && high != "" && low >= high {
		return "", errOrder
	}
	switch {
	case low == "" && high == "":
		return first, nil
	case low == "":
		whole, fraction := split(high)
		if whole == smallest {
			return whole + middle("", fraction), nil
		}
		if whole < high {
			return whole, nil
		}
		if before := decrement(whole); before != smallest {
			return before, nil
		}
		return smallest + middle("", ""), nil
	case high == "":
		whole, fraction := split(low)
		if next := increment(whole); next != "" {
			return next, nil
		}
		return whole + middle(fraction, ""), nil
	}
	whole, fraction := split(low)
	highWhole, highFraction := split(high)
	if whole == highWhole {
		return whole + middle(fraction, highFraction), nil
	}
	if next := increment(whole); next != "" && next < high {
		return next, nil
	}
	return whole + middle(fraction, ""), nil
}

// length returns how long the whole part is that starts with head, or 0.
func length(head byte) int {
	switch {
	case head >= 'a' && head <= 'z':
		return int(head-'a') + 2
	case head >= 'A' && head <= 'Z':
		return int('Z'-head) + 2
	}
	return 0
}

func valid(r string) bool {
	n := length(r[0])
	if n == 0 || len(r) < n || r == smallest || strings.Trim(r, digits) != "" {
		return false
	}
	return len(r) == n || r[len(r)-1] != '0' // 0.50 is 0.5
}

func split(r string) (whole, fraction string) {
	n := length(r[0])
	return r[:n], r[n:]
}

// middle returns the digits of a fraction between two others. An empty high stands for 1.
func middle(low, high string) string {
	if high != "" {
		same := 0
		for same < len(high) && at(low, same) == high[same] {
			same++
		}
		if same > 0 {
			return high[:same] + middle(low[min(same, len(low)):], high[same:])
		}
	}
	from, to := strings.IndexByte(digits, at(low, 0)), len(digits)
	if high != "" {
		to = strings.IndexByte(digits, high[0])
	}
	if to-from > 1 {
		return digits[(from+to+1)/2 : (from+to+1)/2+1]
	}
	if len(high) > 1 {
		return high[:1]
	}
	return digits[from:from+1] + middle(low[min(1, len(low)):], "")
}

func at(fraction string, n int) byte {
	if n < len(fraction) {
		return fraction[n]
	}
	return '0'
}

// increment returns the next whole number, or nothing after the highest one.
func increment(whole string) string {
	b := []byte(whole)
	for n := len(b) - 1; n > 0; n-- {
		if d := strings.IndexByte(digits, b[n]) + 1; d < len(digits) {
			b[n] = digits[d]
			return string(b)
		}
		b[n] = '0'
	}
	switch b[0] {
	case 'Z':
		return first
	case 'z':
		return ""
	}
	return zeros(b[0]+1, '0')
}

// decrement returns the whole number before. There always is one for a valid rank.
func decrement(whole string) string {
	b := []byte(whole)
	for n := len(b) - 1; n > 0; n-- {
		if d := strings.IndexByte(digits, b[n]) - 1; d >= 0 {
			b[n] = digits[d]
			return string(b)
		}
		b[n] = 'z'
	}
	if b[0] == 'a' {
		return "Zz"
	}
	return zeros(b[0]-1, 'z')
}

func zeros(head, digit byte) string {
	return string(head) + strings.Repeat(string(digit), length(head)-1)
}
