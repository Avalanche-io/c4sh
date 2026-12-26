package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Avalanche-io/c4/c4m"
	"github.com/Avalanche-io/c4/scan"
	c4store "github.com/Avalanche-io/c4/store"
)

// cp X.c4m: DIR/ reads content it needs from DIR itself, as c4 patch does,
// so a file DIR already holds can be copied to another name in it with
// nothing in the store (cp leaves the old name in place, as cp -R does). Through 1.0.26 c4sh gave the reconciler only
// its store: the plan counted DIR's bytes as available, and the apply then
// failed ("create DIR/b.txt: file does not exist"; released 1.0.26 exited 0
// after printing it). The renames that read a file another write replaces
// (a swap, a rotation) are safe with core's staging (release/1.0.27); these
// tests run them with an empty store, so DIR is the only copy of the bytes.
func TestCpReadsTheDestinationAsASource(t *testing.T) {
	stamp := time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)
	tree := func(t *testing.T, root string, files map[string]string) {
		t.Helper()
		for rel, body := range files {
			p := filepath.Join(root, filepath.FromSlash(rel))
			os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			os.Chtimes(p, stamp, stamp)
		}
	}
	contents := func(t *testing.T, root string) map[string]string {
		t.Helper()
		got := map[string]string{}
		filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err == nil && info.Mode().IsRegular() {
				rel, _ := filepath.Rel(root, p)
				b, _ := os.ReadFile(p)
				got[filepath.ToSlash(rel)] = string(b)
			}
			return nil
		})
		return got
	}
	show := func(m map[string]string) string {
		var keys []string
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var b strings.Builder
		for _, k := range keys {
			b.WriteString(k + "=" + strings.TrimSpace(m[k]) + " ")
		}
		return b.String()
	}

	for _, c := range []struct {
		name         string
		dest, target map[string]string
		wantCode     int
		wantInStderr string
	}{
		{"a file the folder holds, copied to a new name", map[string]string{"a.txt": "A\n"}, map[string]string{"a.txt": "A\n", "b.txt": "A\n"}, 0, ""},
		{"a file moved to a new name", map[string]string{"a.txt": "A\n"}, map[string]string{"b.txt": "A\n"}, 0, ""},
		{"two names swapped", map[string]string{"a.txt": "A\n", "b.txt": "B\n"}, map[string]string{"a.txt": "B\n", "b.txt": "A\n"}, 0, ""},
		{"three names rotated", map[string]string{"a.txt": "A\n", "b.txt": "B\n", "c.txt": "C\n"}, map[string]string{"a.txt": "C\n", "b.txt": "A\n", "c.txt": "B\n"}, 0, ""},
		{"content in neither the folder nor the store", map[string]string{"a.txt": "A\n"}, map[string]string{"a.txt": "A\n", "n.txt": "N\n"}, 1, "content not local: "},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newBaseRun(t)
			tgt := filepath.Join(r.dir, "target")
			tree(t, tgt, c.target)
			m, err := scan.NewGenerator().GenerateFromPath(tgt)
			if err != nil {
				t.Fatal(err)
			}
			b, err := c4m.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			os.WriteFile(filepath.Join(r.dir, "T.c4m"), b, 0o644)
			st := filepath.Join(r.dir, "store")
			if _, err := c4store.NewTreeStore(st); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(r.dir, "d")
			tree(t, dest, c.dest)
			before := contents(t, dest)

			stderr, code := r.run(t, []string{"C4_STORE=" + st}, "cp", "T.c4m:", "d/")
			if code != c.wantCode {
				t.Fatalf("exit %d, want %d\n%s", code, c.wantCode, stderr)
			}
			got := contents(t, dest)
			if c.wantCode == 0 {
				// cp -R: the target's files, and every other file d had
				want := map[string]string{}
				for k, v := range c.dest {
					want[k] = v
				}
				for k, v := range c.target {
					want[k] = v
				}
				if show(got) != show(want) {
					t.Errorf("d holds %s, want %s\n%s", show(got), show(want), stderr)
				}
				return
			}
			if !strings.Contains(stderr, c.wantInStderr) {
				t.Errorf("stderr does not say %q:\n%s", c.wantInStderr, stderr)
			}
			if show(got) != show(before) {
				t.Errorf("a refused copy changed d: %s, was %s", show(got), show(before))
			}
		})
	}
}
