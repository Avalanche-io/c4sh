package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Avalanche-io/c4/c4m"
	"github.com/Avalanche-io/c4/scan"
)

// With no store configured, every c4sh command that needs one gives the
// advice c4 gives ("set C4_STORE or run c4 id -s in a terminal", core's
// notStoredNote), once. Run in a terminal, c4 id -s offers to make
// ~/.c4/store and writes ~/.c4/config, which c4sh then reads (measured
// 2026-12-16 with core release/1.0.28 4c4dd4f: the c4sh capture after it
// exits 0). Through 1.0.27 c4sh said "add store to ~/.c4/config", and
// cat said it twice, in two wordings, with a third, unreachable one beside
// them.

const storeAdvice = "no content store is configured; set C4_STORE, or run c4 id -s in a terminal"

func TestNoStoreGivesC4sAdvice(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	os.MkdirAll(src, 0755)
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0644)

	// A whole c4m of src, made by the library.
	m, err := scan.Dir(src, scan.WithMode(scan.ModeFull))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := c4m.NewEncoder(&b).Encode(m); err != nil {
		t.Fatal(err)
	}
	whole := filepath.Join(dir, "whole.c4m")
	os.WriteFile(whole, b.Bytes(), 0644)
	empty := filepath.Join(dir, "x.c4m")
	os.WriteFile(empty, nil, 0644)
	bundle := filepath.Join(dir, "bundle")
	os.MkdirAll(filepath.Join(bundle, "store"), 0755)

	cases := map[string]func(){
		"cat":        func() { runCat([]string{whole + ":a.txt"}) },
		"capture":    func() { runCp([]string{src + "/", empty + ":"}) },
		"extract":    func() { runCp([]string{whole + ":", filepath.Join(dir, "out") + "/"}) },
		"multi-dest": func() { runCp([]string{src + "/", empty + ":", filepath.Join(dir, "copy") + "/"}) },
		"pool":       func() { runPool([]string{whole, filepath.Join(dir, "pool")}) },
		"ingest":     func() { runIngest([]string{bundle}) },
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("C4_STORE", "")
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("C4_CONTEXT", "")
			withTestExit(t)

			r, w, _ := os.Pipe()
			orig := os.Stderr
			os.Stderr = w
			code := catchExit(run)
			w.Close()
			os.Stderr = orig
			msg, _ := io.ReadAll(r)

			if code != 1 {
				t.Errorf("exit %d, want 1", code)
			}
			if n := strings.Count(string(msg), storeAdvice); n != 1 {
				t.Errorf("message %q gives c4's advice %d times, want once", msg, n)
			}
			if strings.Contains(string(msg), "~/.c4/config") {
				t.Errorf("message %q sends the user to ~/.c4/config; c4's advice is C4_STORE or c4 id -s in a terminal", msg)
			}
		})
	}
}
