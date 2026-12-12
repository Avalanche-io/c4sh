package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Avalanche-io/c4/c4m"
)

// namedBase reads c4m text itself only because the pinned decoder has no
// answer under a chain. Wherever the decoder does record a base, the two
// must agree; where the decoder refuses the text, c4sh refuses it either
// way. Each vector is tried as written, after a blank line, after a line of
// spaces, and with CRLF line endings; and a c4m with no base names none.
func TestNamedBaseAgreesWithTheDecoder(t *testing.T) {
	vectors := baseVectors(t)
	// The control: a c4m with no base, a scan of a real tree.
	whole := filepath.Join(t.TempDir(), "whole")
	writeWholeTree(t, whole)
	plain := []byte(baseScanText(t, whole))
	for name, body := range vectors {
		for _, v := range []struct {
			form string
			b    []byte
		}{
			{"as written", body},
			{"after a blank line", append([]byte("\n"), body...)},
			{"after a line of spaces", append([]byte("   \n"), body...)},
			{"with CRLF", bytes.ReplaceAll(body, []byte("\n"), []byte("\r\n"))},
		} {
			t.Run(name+", "+v.form, func(t *testing.T) {
				id, named := namedBase(v.b)
				m, err := c4m.NewDecoder(bytes.NewReader(v.b)).Decode()
				switch {
				case err != nil:
					// The decoder refuses this text itself (the 1.0.26 form's
					// trailing ID is an empty section to it; CR is not allowed).
					// c4sh refuses it too, and names the base when it can.
					t.Logf("the decoder refuses it (%v); first line names a base: %v", err, named)
				case !m.Base.IsNil():
					if !named || id != m.Base {
						t.Errorf("the decoder records base %s; the first line gives %v (%s)", m.Base, named, id)
					}
				case named:
					// The decoder's answer under a chain: Base empty after the
					// second section. Only a chain may land here.
					if !strings.Contains(name, "two-sections") {
						t.Errorf("the first line names %s where the decoder records no base, outside a chain", id)
					}
				}
			})
		}
	}
	if _, named := namedBase(plain); named {
		t.Error("a c4m with no base names one")
	}
	if m, err := c4m.NewDecoder(bytes.NewReader(plain)).Decode(); err != nil || !m.Base.IsNil() {
		t.Errorf("the control is not a plain c4m to the decoder: %v", err)
	}
}
