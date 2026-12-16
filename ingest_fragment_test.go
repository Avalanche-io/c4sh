package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	c4store "github.com/Avalanche-io/c4/store"
)

// A bundle holding a c4m that names a base (a message fragment) is refused
// before anything is taken in: no object is copied into the store and no
// c4m into the current folder, exit 1, with one message that names the
// base. Measured on 1.0.27 (e32ee67): the objects and the fragment were
// copied, the message said "nothing was changed", and the next line said
// "d1.c4m ready", exit 1.
func TestIngestRefusesABundleHoldingAFragment(t *testing.T) {
	vectors := baseVectors(t)
	dir := t.TempDir()
	bundle := filepath.Join(dir, "bundle")
	bstore, err := c4store.NewTreeStore(filepath.Join(bundle, "store"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bstore.Put(strings.NewReader("a\n")); err != nil {
		t.Fatal(err)
	}
	frag := vectors["two-entries.c4m"]
	os.WriteFile(filepath.Join(bundle, "frag.c4m"), frag, 0o644)

	local := filepath.Join(dir, "local")
	os.MkdirAll(local, 0o755)
	here := filepath.Join(dir, "here")
	os.MkdirAll(here, 0o755)
	t.Chdir(here)
	t.Setenv("C4_STORE", local)
	t.Setenv("C4_CONTEXT", "")
	withTestExit(t)

	ro, wo, _ := os.Pipe()
	re, we, _ := os.Pipe()
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = wo, we
	code := catchExit(func() { runIngest([]string{bundle}) })
	wo.Close()
	we.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	out, _ := io.ReadAll(ro)
	msg, _ := io.ReadAll(re)
	all := string(out) + string(msg)

	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if !strings.Contains(all, theBase(t, vectors)) {
		t.Errorf("output %q does not name the base", all)
	}
	if strings.Contains(all, "ready") {
		t.Errorf("output %q says a c4m is ready", all)
	}
	var objs int
	filepath.Walk(local, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			objs++
		}
		return nil
	})
	if objs != 0 {
		t.Errorf("the local store holds %d objects; nothing should be taken in", objs)
	}
	if ents, _ := os.ReadDir(here); len(ents) != 0 {
		t.Errorf("the current folder holds %d entries; no c4m should be copied", len(ents))
	}
}
