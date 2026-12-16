package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A pull whose c4m is refused (here, a message fragment: its first line
// names a base) leaves nothing behind: the c4m is fetched under a temporary
// name, read, and only then moved into place. Measured on 1.0.27
// (e32ee67): the refused c4m was left at the destination, and one already
// there under that name was written over, exit 1.
func TestRsyncPullRefusedLeavesNothingBehind(t *testing.T) {
	e := newRsyncEnv(t)
	vectors := baseVectors(t)
	frag := vectors["two-entries.c4m"]
	os.WriteFile(filepath.Join(e.remoteHome, "deliveries", "frag.c4m"), frag, 0o644)

	t.Run("into a folder", func(t *testing.T) {
		into := filepath.Join(e.dir, "pulled")
		os.MkdirAll(into, 0o755)
		code, out := runRsyncCapturing(t, "fakehost:deliveries/frag.c4m", into)
		if code != 1 {
			t.Errorf("exit %d, want 1:\n%s", code, out)
		}
		if !strings.Contains(out, theBase(t, vectors)) {
			t.Errorf("output does not name the base:\n%s", out)
		}
		if ents, _ := os.ReadDir(into); len(ents) != 0 {
			t.Errorf("%s holds %d entries after a refused pull", into, len(ents))
		}
	})

	t.Run("over a c4m already there", func(t *testing.T) {
		dst := filepath.Join(e.dir, "kept.c4m")
		mine := []byte("not a c4m anyone should lose\n")
		os.WriteFile(dst, mine, 0o644)
		code, out := runRsyncCapturing(t, "fakehost:deliveries/frag.c4m", dst)
		if code != 1 {
			t.Errorf("exit %d, want 1:\n%s", code, out)
		}
		if now, _ := os.ReadFile(dst); !bytes.Equal(now, mine) {
			t.Errorf("%s was written over by a refused pull:\n%s", dst, now)
		}
		ents, _ := os.ReadDir(e.dir)
		for _, en := range ents {
			if strings.HasPrefix(en.Name(), ".c4sh-pull") {
				t.Errorf("a temporary %s was left behind", en.Name())
			}
		}
	})
}
