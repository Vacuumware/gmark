package overlay

import (
	"bytes"
	"testing"
)

func TestScriptHasOneRequireTokenLine(t *testing.T) {
	if n := bytes.Count(Script, requireTokenLine); n != 1 {
		t.Fatalf("gmark.js holds %q %d times, want once", requireTokenLine, n)
	}
	if bytes.Contains(Script, []byte("REQUIRE_TOKEN = false")) {
		t.Fatal("gmark.js must default to REQUIRE_TOKEN = true")
	}
}

func TestScriptFor(t *testing.T) {
	if got := ScriptFor(true); !bytes.Equal(got, Script) {
		t.Error("ScriptFor(true) should be the script unchanged")
	}

	off := ScriptFor(false)
	if bytes.Contains(off, requireTokenLine) {
		t.Error("ScriptFor(false) still requires the token")
	}
	if n := bytes.Count(off, []byte("var REQUIRE_TOKEN = false;")); n != 1 {
		t.Errorf("ScriptFor(false) holds the false line %d times, want once", n)
	}
	// Only that one line differs.
	back := bytes.Replace(off, []byte("var REQUIRE_TOKEN = false;"), requireTokenLine, 1)
	if !bytes.Equal(back, Script) {
		t.Error("ScriptFor(false) changes more than the REQUIRE_TOKEN line")
	}
	if !bytes.Equal(ScriptFor(true), Script) {
		t.Error("ScriptFor(false) modified the embedded script")
	}
}
