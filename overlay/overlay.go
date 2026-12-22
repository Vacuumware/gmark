// Package overlay embeds gmark.js, so the single gmark binary can serve it.
// The embedding lives here because go:embed cannot reach files outside the
// package directory.
package overlay

import _ "embed"

// Script is the overlay script, served unchanged at /gmark.js.
//
//go:embed gmark.js
var Script []byte
