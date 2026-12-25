//go:build ee

package main

import "github.com/Moccilabs/pacetion/ee"

// This file is the only place in the core that may import ee. Paid modules
// register themselves here.
func init() { edition = ee.Edition }
