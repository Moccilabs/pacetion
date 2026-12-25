package main

// edition tells which code this binary contains. ee.go changes it in builds with
// the `ee` tag; the core never depends on code in ee/ (AD-7).
var edition = "core"
