package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Avalanche-io/c4"
	"github.com/Avalanche-io/c4/c4m"
	"github.com/Avalanche-io/c4/scan"
	c4store "github.com/Avalanche-io/c4/store"
)

// cp from a c4m whose content the store lacks exits 1, naming the missing
// C4 ID, and writes nothing, in every shape, the real binary run. Through
// 1.0.26 the shapes that copy one path from inside a c4m (a one-entry c4m,
// X.c4m:FILE, X.c4m:SUB/) printed "content not found" and exited 0; fixed
// on this line by 427937d. The several-entry shapes already exited 1.
func TestCpWithMissingContentExits1AndWritesNothing(t *testing.T) {
	r := newBaseRun(t)
	write := func(rel, body string) {
		p := filepath.Join(r.dir, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	describe := func(tree, name string) {
		m, err := scan.NewGenerator().GenerateFromPath(filepath.Join(r.dir, tree))
		if err != nil {
			t.Fatal(err)
		}
		b, err := c4m.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(r.dir, name), b, 0o644)
	}
	write("one/x", "x\n")
	write("tree/b", "b\n")
	write("tree/sub/s", "s\n")
	describe("one", "one.c4m")
	describe("tree", "tree.c4m")
	st := filepath.Join(r.dir, "store")
	if _, err := c4store.NewTreeStore(st); err != nil {
		t.Fatal(err)
	}
	idOf := func(body string) string { return c4.Identify(strings.NewReader(body)).String() }

	for _, c := range []struct {
		name, src, missing string
	}{
		{"a one-entry c4m", "one.c4m:", idOf("x\n")},
		{"one file inside a c4m", "tree.c4m:b", idOf("b\n")},
		{"a folder inside a c4m", "tree.c4m:sub/", idOf("s\n")},
	} {
		t.Run(c.name, func(t *testing.T) {
			dest := filepath.Join(r.dir, "d-"+strings.NewReplacer("/", "_", ":", "_", ".", "_").Replace(c.src))
			os.MkdirAll(dest, 0o755)
			os.WriteFile(filepath.Join(dest, "keep"), []byte("keep\n"), 0o644)
			stderr, code := r.run(t, []string{"C4_STORE=" + st}, "cp", c.src, dest+"/")
			if code != 1 {
				t.Errorf("rc %d, want 1; stderr:\n%s", code, stderr)
			}
			if !strings.Contains(stderr, c.missing) {
				t.Errorf("stderr does not name the missing C4 ID %s:\n%s", c.missing, stderr)
			}
			names, _ := os.ReadDir(dest)
			if len(names) != 1 || names[0].Name() != "keep" {
				t.Errorf("the destination changed: %v", names)
			}
			if b, _ := os.ReadFile(filepath.Join(dest, "keep")); string(b) != "keep\n" {
				t.Errorf("keep now holds %q", b)
			}
		})
	}
}
