package license

// officialKeys are the public keys of the product owner, by their ID. `pacetion license keygen`
// prints the line for a new one. A key stays here as long as licenses that it signed are valid.
//
// While this list is empty, an official build accepts no license key at all.
var officialKeys = map[string]string{}

// Keys returns the public keys that this build accepts.
func Keys() PublicKeys {
	keys := parsePublicKeys(officialKeys)
	for id, key := range parsePublicKeys(testKeys) {
		keys[id] = key
	}
	return keys
}
