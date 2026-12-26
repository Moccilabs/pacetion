package main

import "testing"

func TestNameIn(t *testing.T) {
	t.Parallel()
	header := string(make([]byte, 12))
	for query, want := range map[string]string{
		header + "\x05clerk\x07example\x00\x00\x01\x00\x01": "clerk.example",
		header + "\x00\x00\x01\x00\x01":                     "",
		header + "\x05cle":                                  "",
		"short":                                             "",
	} {
		if got, ok := nameIn([]byte(query)); got != want || ok != (want != "") {
			t.Errorf("nameIn(%q) = %q, %v", query, got, ok)
		}
	}
}

func TestParseRemote(t *testing.T) {
	t.Parallel()
	for address, want := range map[string]string{
		"010200C0:0050":                         "192.0.2.1:80",
		"0000000000000000FFFF0000010200C0:01BB": "192.0.2.1:443",
		"B80D0120000000000000000001000000:01BB": "[2001:db8::1]:443",
	} {
		if got, err := parseRemote(address); err != nil || got.String() != want {
			t.Errorf("parseRemote(%s) = %v, %v", address, got, err)
		}
	}
}
