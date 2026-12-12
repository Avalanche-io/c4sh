package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	c4store "github.com/Avalanche-io/c4/store"
)

// `c4sh cp X.c4m: DIR/` onto a folder that already exists writes what X
// names and removes nothing, as `cp -R` does: a file X names replaces the
// file of that name, and every other file and folder in DIR stays. Through
// 1.0.26 a c4m naming two or more entries was handed to reconcile, which
// made DIR equal to it: every other file was removed, with exit 0 and no
// copy kept, and a file holding the same bytes as one X names was moved
// to that name rather than copied.
//
// Each case is a real run: the source c4m is a scan of a real folder, the
// destination a real folder, and the result is read back from disk.

type keepCase struct {
	name  string
	src   map[string]string // the folder the c4m is a scan of
	dest  map[string]string // the destination folder before cp
	empty []string          // empty folders in the destination before cp
	store bool              // the store holds every content src holds
}

// keepWriteTree writes files (slash-separated paths) and empty folders under dir.
func keepWriteTree(t *testing.T, dir string, files map[string]string, empty []string) {
	t.Helper()
	at := time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)
	for p, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		os.Chtimes(full, at, at)
	}
	for _, p := range empty {
		if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(p)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// keepReadTree is every file under dir (slash-separated path to bytes) and
// every folder (with a trailing slash, mapped to "").
func keepReadTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if info.IsDir() {
			out[rel+"/"] = ""
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[rel] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func keepTreeString(m map[string]string) string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		if !strings.HasSuffix(k, "/") {
			b.WriteString(" = " + strings.TrimSuffix(m[k], "\n"))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// cpRDResult is what `cp -R src/ dest/` leaves: dest's files and folders,
// with src's files written over the ones of the same name.
func cpRDResult(c keepCase) map[string]string {
	out := map[string]string{}
	add := func(files map[string]string) {
		for p, body := range files {
			out[p] = body
			for d := filepath.ToSlash(filepath.Dir(p)); d != "."; d = filepath.ToSlash(filepath.Dir(d)) {
				out[d+"/"] = ""
			}
		}
	}
	add(c.dest)
	add(c.src)
	for _, p := range c.empty {
		out[p+"/"] = ""
	}
	return out
}

func TestCpOntoAFolderRemovesNothing(t *testing.T) {
	cases := []keepCase{
		{
			name:  "two entries onto a folder holding one of them and another file",
			src:   map[string]string{"a.txt": "a\n", "c.txt": "c\n"},
			dest:  map[string]string{"a.txt": "a\n", "keep.txt": "keep\n"},
			store: true,
		},
		{
			name:  "one entry onto a folder holding another file",
			src:   map[string]string{"a.txt": "a\n"},
			dest:  map[string]string{"keep.txt": "keep\n"},
			store: true,
		},
		{
			name:  "a file the c4m names with other bytes is overwritten, the rest kept",
			src:   map[string]string{"a.txt": "new a\n", "c.txt": "c\n"},
			dest:  map[string]string{"a.txt": "old a\n", "keep.txt": "keep\n"},
			store: true,
		},
		{
			name:  "a file holding the bytes of one the c4m names is copied from, not moved",
			src:   map[string]string{"a.txt": "a\n", "c.txt": "same bytes\n"},
			dest:  map[string]string{"a.txt": "a\n", "keep.txt": "same bytes\n"},
			store: false,
		},
		{
			name:  "nested: a folder's other files and an empty folder are kept",
			src:   map[string]string{"sub/x.txt": "x\n", "top.txt": "top\n"},
			dest:  map[string]string{"sub/y.txt": "y\n", "sub/deep/z.txt": "z\n", "other/w.txt": "w\n"},
			empty: []string{"emptydir", "sub/emptytoo"},
			store: true,
		},
	}
	r := newBaseRun(t)
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			base := filepath.Join(r.dir, "case"+string(rune('a'+i)))
			src, dest, store := filepath.Join(base, "src"), filepath.Join(base, "dest"), filepath.Join(base, "store")
			keepWriteTree(t, src, c.src, nil)
			keepWriteTree(t, dest, c.dest, c.empty)
			os.MkdirAll(store, 0o755)
			if c.store {
				s, err := c4store.NewTreeStore(store)
				if err != nil {
					t.Fatal(err)
				}
				for _, body := range c.src {
					if _, err := s.Put(strings.NewReader(body)); err != nil {
						t.Fatal(err)
					}
				}
			}
			c4mPath := filepath.Join(base, "src.c4m")
			if err := os.WriteFile(c4mPath, []byte(baseScanText(t, src)), 0o644); err != nil {
				t.Fatal(err)
			}
			stderr, code := r.run(t, []string{"C4_STORE=" + store}, "cp", c4mPath+":", dest+"/")
			if code != 0 {
				t.Fatalf("c4sh cp: exit %d\n%s", code, stderr)
			}
			want, got := keepTreeString(cpRDResult(c)), keepTreeString(keepReadTree(t, dest))
			if got != want {
				t.Errorf("the folder after cp is not what cp -R leaves:\nwant:\n%s\ngot:\n%s\nstderr:\n%s", want, got, stderr)
			}
		})
	}
}
