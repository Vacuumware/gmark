// Package overlay embeds gmark.js, so the single gmark binary can serve it.
// The embedding lives here because go:embed cannot reach files outside the
// package directory.
package overlay

import (
	"bytes"
	_ "embed"
)

// Script is the overlay script as written in gmark.js.
//
//go:embed gmark.js
var Script []byte

// requireTokenLine is the one line of gmark.js that holds the
// require_token setting.
var requireTokenLine = []byte("var REQUIRE_TOKEN = true;")

// ScriptFor returns the script to serve for the require_token setting:
// Script unchanged when requireToken is true, else Script with its
// REQUIRE_TOKEN line set to false.
func ScriptFor(requireToken bool) []byte {
	if requireToken {
		return Script
	}
	return bytes.Replace(Script, requireTokenLine, []byte("var REQUIRE_TOKEN = false;"), 1)
}
