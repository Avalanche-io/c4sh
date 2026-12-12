package main

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Avalanche-io/c4"
	"github.com/Avalanche-io/c4/c4m"
	c4store "github.com/Avalanche-io/c4/store"
)

// pool bundles a c4m's objects, and ingest takes a bundle in. An object
// whose bytes are not the C4 ID asked for is missing, named by its path and
// C4 ID, and the run fails; the wrong bytes never enter the bundle or the
// store under their own C4 ID. Through 1.0.26 pool put them in under their
// own ID and reported the bundle complete, and ingest copied them in and
// reported success. The c4m copies (pool's into the bundle, ingest's into
// the current folder) are written beside and renamed, and ingest never
// replaces a different c4m of the same name.

// poolFiles are the tree every pool test scans.
var poolFiles = map[string]string{"a.txt": "aaaa\n", "b.txt": "bbbb\n", "sub/c.txt": "cccc\n"}

type poolRun struct {
	*baseRun
	c4mPath, store string
	ids            map[string]c4.ID // path -> C4 ID, from the scan
}

// newPoolRun scans a real tree into x.c4m and fills a store with its files.
func newPoolRun(t *testing.T) *poolRun {
	t.Helper()
	r := &poolRun{baseRun: newBaseRun(t), ids: map[string]c4.ID{}}
	tree := filepath.Join(r.dir, "tree")
	at := time.Date(2021, 3, 4, 5, 6, 0, 0, time.UTC)
	for p, body := range poolFiles {
		full := filepath.Join(tree, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte(body), 0o644)
		os.Chtimes(full, at, at)
		r.ids[p] = c4.Identify(strings.NewReader(body))
	}
	os.Chtimes(filepath.Join(tree, "sub"), at, at)
	os.Chtimes(tree, at, at)
	r.c4mPath = filepath.Join(r.dir, "x.c4m")
	os.WriteFile(r.c4mPath, []byte(baseScanText(t, tree)), 0o644)
	r.store = filepath.Join(r.dir, "store")
	s, err := c4store.NewTreeStore(r.store)
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range poolFiles {
		if _, err := s.Put(strings.NewReader(body)); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

// objectFile is the file holding id's object under a store folder, or "".
func objectFile(dir string, id c4.ID) string {
	var found string
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Name() == id.String() {
			found = p
		}
		return nil
	})
	return found
}

// storeIDs is every object a store folder holds, by file name.
func storeIDs(dir string) []string {
	var out []string
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && !strings.HasPrefix(info.Name(), ".") {
			out = append(out, info.Name())
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func overwrite(t *testing.T, path string, body []byte) {
	t.Helper()
	if path == "" {
		t.Fatal("no object file to overwrite")
	}
	os.Chmod(path, 0o644)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
}

func idsOf(bodies ...string) []string {
	var out []string
	for _, b := range bodies {
		out = append(out, c4.Identify(strings.NewReader(b)).String())
	}
	sort.Strings(out)
	return out
}

// pool from a store whose object for b.txt is damaged: b.txt is missing,
// named, rc non-zero, and the wrong bytes are not in the bundle. Where the
// wrong bytes are another file's the c4m names (a.txt's), that object is in
// the bundle once, from a.txt's own object, and b.txt is still missing.
func TestPoolCountsAnObjectThatIsNotItsIDAsMissing(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"other bytes of the same length", "BBBB\n"},
		{"its first two bytes", "bb"},
		{"the bytes of a file the c4m names (a.txt)", "aaaa\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newPoolRun(t)
			overwrite(t, objectFile(r.store, r.ids["b.txt"]), []byte(tc.body))
			bundle := filepath.Join(r.dir, "bundle")
			stderr, code := r.run(t, []string{"C4_STORE=" + r.store}, "pool", r.c4mPath, bundle)
			if code == 0 {
				t.Errorf("pool: exit 0 with b.txt's object damaged")
			}
			for _, want := range []string{"b.txt", r.ids["b.txt"].String()} {
				if !strings.Contains(stderr, want) {
					t.Errorf("pool's stderr does not name %q:\n%s", want, stderr)
				}
			}
			got := storeIDs(filepath.Join(bundle, "store"))
			want := idsOf("aaaa\n", "cccc\n")
			if strings.Join(got, " ") != strings.Join(want, " ") {
				t.Errorf("the bundle holds %q, want only a.txt's and sub/c.txt's objects %q", got, want)
			}
		})
	}
}

// ingest of a bundle that lacks an object its c4m names (b.txt's), or holds
// one whose bytes are not its name: the object is named, rc non-zero, and
// the store doesn't take wrong bytes in under their own ID.
func TestIngestNamesWhatTheBundleLacks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		damage func(t *testing.T, obj string)
	}{
		{"the object is not in the bundle", func(t *testing.T, obj string) { os.Remove(obj) }},
		{"the object holds other bytes", func(t *testing.T, obj string) { overwrite(t, obj, []byte("BBBB\n")) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newPoolRun(t)
			bundle := filepath.Join(r.dir, "bundle")
			if stderr, code := r.run(t, []string{"C4_STORE=" + r.store}, "pool", r.c4mPath, bundle); code != 0 {
				t.Fatalf("pool of a sound store: exit %d\n%s", code, stderr)
			}
			tc.damage(t, objectFile(filepath.Join(bundle, "store"), r.ids["b.txt"]))
			cwd := filepath.Join(r.dir, "cwd")
			os.MkdirAll(cwd, 0o755)
			local := filepath.Join(r.dir, "local")
			stderr, code := r.runIn(t, cwd, []string{"C4_STORE=" + local}, "ingest", bundle)
			if code == 0 {
				t.Errorf("ingest: exit 0 where %s", tc.name)
			}
			if !strings.Contains(stderr, r.ids["b.txt"].String()) {
				t.Errorf("ingest's stderr does not name b.txt's C4 ID:\n%s", stderr)
			}
			if got := storeIDs(local); strings.Join(got, " ") != strings.Join(idsOf("aaaa\n", "cccc\n"), " ") {
				t.Errorf("the store holds %q, want only a.txt's and sub/c.txt's objects", got)
			}
		})
	}
}

// ingest never replaces a different c4m of the same name in the current
// folder; one that is byte for byte the bundle's is left as it is.
func TestIngestDoesNotReplaceADifferentC4m(t *testing.T) {
	r := newPoolRun(t)
	bundle := filepath.Join(r.dir, "bundle")
	if stderr, code := r.run(t, []string{"C4_STORE=" + r.store}, "pool", r.c4mPath, bundle); code != 0 {
		t.Fatalf("pool: exit %d\n%s", code, stderr)
	}
	cwd := filepath.Join(r.dir, "cwd")
	os.MkdirAll(cwd, 0o755)
	mine := []byte("a different c4m the user keeps\n")
	os.WriteFile(filepath.Join(cwd, "x.c4m"), mine, 0o644)
	stderr, code := r.runIn(t, cwd, []string{"C4_STORE=" + filepath.Join(r.dir, "local")}, "ingest", bundle)
	if code == 0 {
		t.Errorf("ingest: exit 0 over a different x.c4m")
	}
	if now, _ := os.ReadFile(filepath.Join(cwd, "x.c4m")); !bytes.Equal(now, mine) {
		t.Errorf("ingest replaced the different x.c4m:\n%s", now)
	}
	if !strings.Contains(stderr, "x.c4m") {
		t.Errorf("ingest's stderr does not name x.c4m:\n%s", stderr)
	}
	// The same c4m already there is fine.
	same := mustRead(t, r.c4mPath)
	os.WriteFile(filepath.Join(cwd, "x.c4m"), same, 0o644)
	if stderr, code := r.runIn(t, cwd, []string{"C4_STORE=" + filepath.Join(r.dir, "local2")}, "ingest", bundle); code != 0 {
		t.Errorf("ingest over the same x.c4m: exit %d\n%s", code, stderr)
	}
}

// The control: a sound store pools and ingests as before. The bundle holds
// exactly the c4m's file objects, its c4m is the source byte for byte, and
// ingest takes every object and the c4m.
func TestPoolAndIngestOfASoundStore(t *testing.T) {
	r := newPoolRun(t)
	bundle := filepath.Join(r.dir, "bundle")
	if stderr, code := r.run(t, []string{"C4_STORE=" + r.store}, "pool", r.c4mPath, bundle); code != 0 {
		t.Fatalf("pool: exit %d\n%s", code, stderr)
	}
	if got := storeIDs(filepath.Join(bundle, "store")); strings.Join(got, " ") != strings.Join(idsOf("aaaa\n", "bbbb\n", "cccc\n"), " ") {
		t.Errorf("the bundle holds %q", got)
	}
	if !bytes.Equal(mustRead(t, filepath.Join(bundle, "x.c4m")), mustRead(t, r.c4mPath)) {
		t.Error("the bundle's x.c4m is not the source byte for byte")
	}
	// Its mode is what os.Create gave the copy before: the platform default.
	probe := filepath.Join(r.dir, "mode-probe")
	if f, err := os.Create(probe); err == nil {
		f.Close()
		want, _ := os.Stat(probe)
		got, _ := os.Stat(filepath.Join(bundle, "x.c4m"))
		if got.Mode().Perm() != want.Mode().Perm() {
			t.Errorf("the bundle's x.c4m is %v, want the platform default %v", got.Mode().Perm(), want.Mode().Perm())
		}
	}
	if _, err := c4m.NewDecoder(bytes.NewReader(mustRead(t, filepath.Join(bundle, "x.c4m")))).Decode(); err != nil {
		t.Errorf("the bundle's x.c4m: %v", err)
	}
	cwd := filepath.Join(r.dir, "cwd")
	os.MkdirAll(cwd, 0o755)
	local := filepath.Join(r.dir, "local")
	if stderr, code := r.runIn(t, cwd, []string{"C4_STORE=" + local}, "ingest", bundle); code != 0 {
		t.Fatalf("ingest: exit %d\n%s", code, stderr)
	}
	if got := storeIDs(local); strings.Join(got, " ") != strings.Join(idsOf("aaaa\n", "bbbb\n", "cccc\n"), " ") {
		t.Errorf("the store holds %q", got)
	}
	if !bytes.Equal(mustRead(t, filepath.Join(cwd, "x.c4m")), mustRead(t, r.c4mPath)) {
		t.Error("ingest's x.c4m is not the bundle's byte for byte")
	}
	for _, d := range []string{bundle, cwd} {
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				t.Errorf("left in %s: %s", d, e.Name())
			}
		}
	}
}

// runIn runs c4sh in dir and returns its stderr and exit code.
func (r *baseRun) runIn(t *testing.T, dir string, extra []string, args ...string) (string, int) {
	t.Helper()
	saved := r.dir
	r.dir = dir
	defer func() { r.dir = saved }()
	return r.run(t, extra, args...)
}
