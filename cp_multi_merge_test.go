package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Avalanche-io/c4/c4m"
	"github.com/Avalanche-io/c4/scan"
)

// X.c4m: as a cp destination means one thing whether it is the only
// destination or one of several: the source is copied INTO the c4m, as
// cp -R copies into a folder, and every entry the source doesn't name is
// kept. Through 1.0.27 the several-destination form (cp SRC/ X.c4m: D/)
// replaced X.c4m with the source's description, rc 0, silently: every
// entry only X.c4m held was gone, against "cp never removes what the source
// doesn't name". The results are compared as whole descriptions: the
// several-destination form writes the c4m the single form writes.

func writeSettledTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	at := time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o644)
		os.Chtimes(p, at, at)
	}
	folder := time.Date(2025, 1, 1, 1, 1, 0, 0, time.UTC)
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && info.IsDir() {
			os.Chtimes(p, folder, folder)
		}
		return nil
	})
}

// wholeC4m is the library's description of dir.
func wholeC4m(t *testing.T, dir string) []byte {
	t.Helper()
	m, err := scan.Dir(dir, scan.WithMode(scan.ModeFull))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := c4m.NewEncoder(&b).Encode(m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCpIntoAnExistingC4mKeepsWhatTheSourceDoesNotName(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	writeSettledTree(t, src, map[string]string{"a.txt": "a\n", "sub/s.txt": "s\n"})
	other := filepath.Join(dir, "other")
	writeSettledTree(t, other, map[string]string{"keep.txt": "keep\n", "sub/k.txt": "k\n", "only/o.txt": "o\n"})
	existing := wholeC4m(t, other)

	t.Setenv("C4_STORE", filepath.Join(dir, "store"))
	t.Setenv("C4_CONTEXT", "")
	withTestExit(t)

	single := filepath.Join(dir, "single.c4m")
	several := filepath.Join(dir, "several.c4m")
	os.WriteFile(single, existing, 0o644)
	os.WriteFile(several, existing, 0o644)
	copyDir := filepath.Join(dir, "copy")

	if code := catchExit(func() { runCp([]string{src + "/", single + ":"}) }); code != -1 {
		t.Fatalf("single destination: exit %d", code)
	}
	if code := catchExit(func() { runCp([]string{src + "/", several + ":", copyDir + "/"}) }); code != -1 {
		t.Fatalf("several destinations: exit %d", code)
	}

	got1, _ := os.ReadFile(single)
	got2, _ := os.ReadFile(several)
	m, err := c4m.Unmarshal(got1)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"keep.txt", "sub/k.txt", "only/o.txt", "a.txt", "sub/s.txt"} {
		if m.GetEntry(p) == nil {
			t.Errorf("single destination: %s is missing from the result", p)
		}
	}
	if !bytes.Equal(got1, got2) {
		t.Errorf("the several-destination form wrote another c4m than the single form:\nsingle:\n%s\nseveral:\n%s", got1, got2)
	}
	// The folder destination is the source's copy.
	if !bytes.Equal(wholeC4m(t, copyDir), wholeC4m(t, src)) {
		t.Errorf("the folder destination is not a copy of the source")
	}
}

// A fragment (a c4m whose first line names a base) as one of several
// destinations is refused before any destination is touched.
func TestCpToAFragmentAndAFolderTouchesNothing(t *testing.T) {
	vectors := baseVectors(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	writeSettledTree(t, src, map[string]string{"a.txt": "a\n"})
	store := filepath.Join(dir, "store")
	t.Setenv("C4_STORE", store)
	t.Setenv("C4_CONTEXT", "")
	withTestExit(t)

	frag := filepath.Join(dir, "frag.c4m")
	body := vectors["two-entries.c4m"]
	os.WriteFile(frag, body, 0o644)
	copyDir := filepath.Join(dir, "copy")

	r, w, _ := os.Pipe()
	orig := os.Stderr
	os.Stderr = w
	code := catchExit(func() { runCp([]string{src + "/", frag + ":", copyDir + "/"}) })
	w.Close()
	os.Stderr = orig
	var msg bytes.Buffer
	msg.ReadFrom(r)

	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if !strings.Contains(msg.String(), theBase(t, vectors)) {
		t.Errorf("message %q does not name the base", msg.String())
	}
	if now, _ := os.ReadFile(frag); !bytes.Equal(now, body) {
		t.Errorf("the fragment changed:\n%s", now)
	}
	if _, err := os.Stat(copyDir); !os.IsNotExist(err) {
		t.Errorf("the folder destination was made (%v); nothing should be touched", err)
	}
	if ents, _ := os.ReadDir(store); len(ents) != 0 {
		t.Errorf("the store holds %d entries; nothing should be stored", len(ents))
	}
}
