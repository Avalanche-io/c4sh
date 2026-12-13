package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Avalanche-io/c4/c4m"
	"github.com/Avalanche-io/c4/scan"
	c4store "github.com/Avalanche-io/c4/store"
)

// cp X.c4m: DIR/ refuses a kind change, a file in DIR where the c4m has a
// folder of that name or a folder where it has a file, before anything is
// written: rc 1, the path named, DIR as it was. cp never keeps a copy of
// what it removes, so replacing the one with the other would remove the
// user's file or folder with no copy kept. Core 1.0.26
// failed the replacement part way, which left the file by accident; core
// 1.0.27 can do it, and cp refuses it instead. A copy onto a folder holding
// other files is unchanged: other files in the folder are removed, as
// before.
func TestCpRefusesAKindChange(t *testing.T) {
	stamp := time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)
	write := func(t *testing.T, p, body string) {
		t.Helper()
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		os.Chtimes(p, stamp, stamp)
	}
	describe := func(t *testing.T, root string) string {
		t.Helper()
		m, err := scan.NewGenerator().GenerateFromPath(root)
		if err != nil {
			t.Fatal(err)
		}
		b, err := c4m.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	for _, c := range []struct {
		name     string
		target   map[string]string // the c4m's tree: path -> body
		dest     func(t *testing.T, d string)
		wantCode int
		named    string
	}{
		{"a file where the c4m has a folder",
			map[string]string{"sub/x.txt": "x\n", "top.txt": "t\n"},
			func(t *testing.T, d string) { write(t, filepath.Join(d, "sub"), "i am a file\n") },
			1, "sub"},
		{"a folder where the c4m has a file",
			map[string]string{"name": "f\n", "top.txt": "t\n"},
			func(t *testing.T, d string) { write(t, filepath.Join(d, "name", "inner.txt"), "inner\n") },
			1, "name"},
		{"a file one folder down where the c4m has a folder",
			map[string]string{"a/b/x.txt": "x\n"},
			func(t *testing.T, d string) { write(t, filepath.Join(d, "a", "b"), "file\n") },
			1, "a/b"},
		{"other files in the folder are removed, as before",
			map[string]string{"top.txt": "t\n"},
			func(t *testing.T, d string) { write(t, filepath.Join(d, "other.txt"), "o\n") },
			0, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newBaseRun(t)
			tgt := filepath.Join(r.dir, "target")
			for rel, body := range c.target {
				write(t, filepath.Join(tgt, filepath.FromSlash(rel)), body)
			}
			os.WriteFile(filepath.Join(r.dir, "T.c4m"), []byte(describe(t, tgt)), 0o644)
			st := filepath.Join(r.dir, "store")
			if _, err := c4store.NewTreeStore(st); err != nil {
				t.Fatal(err)
			}
			if stderr, code := r.run(t, []string{"C4_STORE=" + st}, "cp", "target/", "S.c4m:"); code != 0 {
				t.Fatalf("storing the target's content: exit %d\n%s", code, stderr)
			}
			dest := filepath.Join(r.dir, "d")
			os.MkdirAll(dest, 0o755)
			c.dest(t, dest)
			before := describe(t, dest)

			stderr, code := r.run(t, []string{"C4_STORE=" + st}, "cp", "T.c4m:", "d/")
			if code != c.wantCode {
				t.Fatalf("exit %d, want %d\n%s", code, c.wantCode, stderr)
			}
			after := describe(t, dest)
			if c.wantCode == 0 {
				if _, err := os.Stat(filepath.Join(dest, "other.txt")); err == nil {
					t.Errorf("other.txt kept; cp removes what the c4m doesn't name")
				}
				if after != describe(t, tgt) {
					t.Errorf("d is not the target:\n%s\nwant:\n%s", after, describe(t, tgt))
				}
				return
			}
			if !strings.Contains(stderr, c.named) || !strings.Contains(stderr, "nothing was written") {
				t.Errorf("stderr does not name %q and say nothing was written:\n%s", c.named, stderr)
			}
			if after != before {
				t.Errorf("a refused cp changed d:\n%s\nwas:\n%s", after, before)
			}
		})
	}
}
