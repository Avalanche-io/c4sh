package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// c4sh cp a b dir/, with plain files and no c4m named, is the system cp's
// job (two sources into a folder). c4sh reads three or more arguments as
// one source and several destinations, so it refuses, saying to use the
// system cp, and writes nothing. Through 1.0.27 it said "multi-dest
// requires a directory source", which told the user nothing about what
// they had typed.
func TestCpPlainFilesSaysUseSystemCp(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.txt")
	b := filepath.Join(dir, "b.txt")
	os.WriteFile(a, []byte("a"), 0644)
	os.WriteFile(b, []byte("b"), 0644)
	dst := filepath.Join(dir, "dst")
	os.MkdirAll(dst, 0755)
	t.Setenv("C4_CONTEXT", "")
	withTestExit(t)

	r, w, _ := os.Pipe()
	orig := os.Stderr
	os.Stderr = w
	code := catchExit(func() { runCp([]string{a, b, dst + "/"}) })
	w.Close()
	os.Stderr = orig
	msg, _ := io.ReadAll(r)

	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if !strings.Contains(string(msg), "use the system cp") {
		t.Errorf("message %q does not say to use the system cp", msg)
	}
	if strings.Contains(string(msg), "multi-dest") {
		t.Errorf("message %q speaks of multi-dest, which the user did not ask for", msg)
	}
	if ents, _ := os.ReadDir(dst); len(ents) != 0 {
		t.Errorf("%s holds %d entries; nothing should be written", dst, len(ents))
	}
	// b.txt, read as a destination, is untouched.
	if got, _ := os.ReadFile(b); string(got) != "b" {
		t.Errorf("b.txt now holds %q", got)
	}
}

// A file source with a c4m among the destinations is still c4sh's
// multi-destination copy, and keeps its own refusal.
func TestCpFileToSeveralWithAC4mStillNeedsAFolder(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.txt")
	os.WriteFile(a, []byte("a"), 0644)
	t.Setenv("C4_CONTEXT", "")
	withTestExit(t)

	r, w, _ := os.Pipe()
	orig := os.Stderr
	os.Stderr = w
	code := catchExit(func() { runCp([]string{a, filepath.Join(dir, "x.c4m") + ":", filepath.Join(dir, "d") + "/"}) })
	w.Close()
	os.Stderr = orig
	msg, _ := io.ReadAll(r)

	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if !strings.Contains(string(msg), "requires a directory source") {
		t.Errorf("message %q", msg)
	}
}
