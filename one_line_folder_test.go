package main

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Avalanche-io/c4"
	"github.com/Avalanche-io/c4/c4m"
	c4store "github.com/Avalanche-io/c4/store"
)

// A c4m that gives a folder as one line (one_line_folder.go) means what the
// same c4m with everything listed means, to every verb. Each check runs a
// verb on both forms of one tree.

type oneLineCase struct {
	dir                string // the working folder, holding src/, nf, L/
	whole, one         string // the two c4m files
	store              string
	wholeText, oneText []byte
}

func newOneLineCase(t *testing.T) *oneLineCase {
	t.Helper()
	c := &oneLineCase{dir: t.TempDir()}
	c.store = filepath.Join(c.dir, "store")
	t.Setenv("C4_STORE", c.store)
	t.Setenv("C4_CONTEXT", "")
	st, err := c4store.NewTreeStore(c.store)
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(c.dir, "src")
	writeSettledTree(t, src, map[string]string{
		"top.txt": "top", "other/x": "x", "sub/a": "a", "sub/b": "b", "sub/deep/c": "c",
	})
	writeSettledTree(t, filepath.Join(c.dir, "L"), map[string]string{"sub/l": "l", "sub/deep/m": "m"})
	writeSettledTree(t, c.dir, map[string]string{"nf": "new"})
	c.wholeText = wholeC4m(t, src)
	m, err := c4m.Unmarshal(c.wholeText)
	if err != nil {
		t.Fatal(err)
	}
	put := func(b []byte) {
		if _, err := st.Put(bytes.NewReader(b)); err != nil {
			t.Fatal(err)
		}
	}
	// What c4 id -s stores: each file's content, each folder's listing.
	for _, e := range m.Entries {
		if e.IsDir() {
			var b bytes.Buffer
			level := c4m.NewManifest()
			for _, k := range m.Children(e) {
				cp := *k
				cp.Depth = 0
				level.AddEntry(&cp)
			}
			level.WriteCanonical(&b)
			if c4.Identify(bytes.NewReader(b.Bytes())) != e.C4ID {
				t.Fatalf("the listing of %s isn't its C4 ID's", e.Name)
			}
			put(b.Bytes())
			continue
		}
		b, err := os.ReadFile(filepath.Join(src, filepath.FromSlash(m.EntryPath(e))))
		if err != nil {
			t.Fatal(err)
		}
		put(b)
	}
	for _, line := range bytes.SplitAfter(c.wholeText, []byte("\n")) {
		if len(line) > 0 && line[0] != ' ' {
			c.oneText = append(c.oneText, line...)
		}
	}
	c.whole, c.one = filepath.Join(c.dir, "whole.c4m"), filepath.Join(c.dir, "one.c4m")
	c.reset(t)
	return c
}

func (c *oneLineCase) reset(t *testing.T) {
	t.Helper()
	for p, b := range map[string][]byte{c.whole: c.wholeText, c.one: c.oneText} {
		if err := os.WriteFile(p, b, 0644); err != nil {
			t.Fatal(err)
		}
	}
}

// expanded is the c4m at p with every folder listed.
func expanded(t *testing.T, p string) string {
	t.Helper()
	m, err := loadManifest(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, missing := new(lister).openUnder(m, nil); len(missing) > 0 {
		t.Fatalf("%s: %v", p, missing)
	}
	b, err := c4m.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// onDisk is every path under dir and what each file holds.
func onDisk(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		b.WriteString(rel)
		if !d.IsDir() {
			data, _ := os.ReadFile(p)
			b.WriteString(" = " + string(data))
		}
		b.WriteByte('\n')
		return nil
	})
	if err != nil {
		return err.Error()
	}
	return b.String()
}

// run runs one verb with T for the c4m under test and D/ for the folder.
func (c *oneLineCase) run(t *testing.T, c4mFile string, args ...string) (int, string) {
	t.Helper()
	full := make([]string, len(args)-1)
	for i, a := range args[1:] {
		a = strings.Replace(a, "T:", c4mFile+":", 1)
		full[i] = strings.Replace(a, "D/", c.dir+"/", 1)
	}
	verb := map[string]func([]string){"cp": runCp, "mv": runMv, "rm": runRm, "mkdir": runMkdir, "ls": runLs, "cat": runCat}[args[0]]
	return captureVerb(t, func() { verb(full) })
}

func captureVerb(t *testing.T, f func()) (int, string) {
	t.Helper()
	withTestExit(t)
	out, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	origErr, origOut := os.Stderr, os.Stdout
	os.Stderr, os.Stdout = out, out
	code := catchExit(f)
	os.Stderr, os.Stdout = origErr, origOut
	b, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	return code, string(b)
}

func TestAFolderGivenAsOneLineIsTheFolder(t *testing.T) {
	c := newOneLineCase(t)
	for _, args := range [][]string{
		{"ls", "T:sub/"}, {"ls", "T:sub/deep"}, {"ls", "T:sub/a"}, {"ls", "T:"},
		{"cat", "T:sub/b"}, {"cat", "T:sub/deep/c"},
		{"cp", "D/nf", "T:sub/"}, {"cp", "D/nf", "T:sub/deep/"}, {"cp", "D/nf", "T:sub/b"}, {"cp", "D/nf", "T:sub/new/"},
		{"cp", "D/L/", "T:"}, {"cp", "D/L", "T:sub"}, {"cp", "D/L/", "T:sub/"},
		{"cp", "D/L", "T:sub", "D/out/"}, {"cp", "D/L/", "T:", "D/out/"},
		{"cp", "T:sub", "D/out"}, {"cp", "T:sub/", "D/out/"}, {"cp", "T:sub/deep/c", "D/out"}, {"cp", "T:", "D/out/"},
		{"cp", "T:sub", "D/x.c4m:"}, {"cp", "T:sub/deep", "D/x.c4m:"}, {"cp", "T:sub/b", "D/x.c4m:"}, {"cp", "T:", "D/x.c4m:"},
		{"mv", "T:top.txt", "T:sub/"}, {"mv", "T:sub", "T:other/"}, {"mv", "T:sub/b", "T:other/"}, {"mv", "T:sub/b", "T:sub/deep/b2"}, {"mv", "T:sub/deep", "T:deep"},
		{"rm", "T:sub/b"}, {"rm", "-r", "T:sub"}, {"rm", "-r", "T:sub/deep"}, {"rm", "T:sub/b", "T:sub/deep/c"},
		{"mkdir", "T:sub/new"}, {"mkdir", "-p", "T:sub/deep/p/q"}, {"mkdir", "T:sub"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			type result struct {
				code              int
				out, c4m, x, disk string
			}
			var got [2]result
			for i, f := range []string{c.whole, c.one} {
				c.reset(t)
				os.RemoveAll(filepath.Join(c.dir, "out"))
				os.Remove(filepath.Join(c.dir, "x.c4m"))
				r := &got[i]
				r.code, r.out = c.run(t, f, args...)
				r.out = strings.ReplaceAll(r.out, f, "T")
				r.c4m = expanded(t, f)
				r.disk = onDisk(t, filepath.Join(c.dir, "out"))
				if x := filepath.Join(c.dir, "x.c4m"); fileThere(x) {
					r.x = expanded(t, x)
				}
			}
			if got[0] != got[1] {
				t.Errorf("one line:  exit %d %q\n%s%s%s\nwhole:     exit %d %q\n%s%s%s",
					got[1].code, got[1].out, got[1].c4m, got[1].x, got[1].disk,
					got[0].code, got[0].out, got[0].c4m, got[0].x, got[0].disk)
			}
		})
	}
}

func fileThere(p string) bool { _, err := os.Stat(p); return err == nil }

// A c4m copied into another meets each other's folders in either form.
func TestCopyingBetweenC4mFilesInEitherForm(t *testing.T) {
	c := newOneLineCase(t)
	other := filepath.Join(c.dir, "L.c4m")
	lWhole := wholeC4m(t, filepath.Join(c.dir, "L"))
	if err := os.WriteFile(other, lWhole, 0644); err != nil {
		t.Fatal(err)
	}
	// L's own listings, so that it too can be given as one line.
	lm, _ := c4m.Unmarshal(lWhole)
	st, _ := c4store.NewTreeStore(c.store)
	for _, e := range lm.Entries {
		if !e.IsDir() {
			continue
		}
		var b bytes.Buffer
		level := c4m.NewManifest()
		for _, k := range lm.Children(e) {
			cp := *k
			cp.Depth = 0
			level.AddEntry(&cp)
		}
		level.WriteCanonical(&b)
		st.Put(&b)
	}
	var lOne []byte
	for _, line := range bytes.SplitAfter(lWhole, []byte("\n")) {
		if len(line) > 0 && line[0] != ' ' {
			lOne = append(lOne, line...)
		}
	}
	want := ""
	for i, tc := range []struct {
		name string
		from []byte
		to   string
	}{{"whole into whole", lWhole, c.whole}, {"one line into whole", lOne, c.whole}, {"whole into one line", lWhole, c.one}, {"one line into one line", lOne, c.one}} {
		c.reset(t)
		os.WriteFile(other, tc.from, 0644)
		if code, out := captureVerb(t, func() { runCp([]string{other + ":", tc.to + ":"}) }); code > 0 {
			t.Fatalf("%s: exit %d: %s", tc.name, code, out)
		}
		got := expanded(t, tc.to)
		if i == 0 {
			want = got
			for _, name := range []string{" a ", " b ", " c ", " l ", " m "} {
				if !strings.Contains(want, name) {
					t.Fatalf("the merged c4m lacks%s:\n%s", name, want)
				}
			}
		}
		if got != want {
			t.Errorf("%s gives\n%swant\n%s", tc.name, got, want)
		}
	}
}

// An edit opens the folders on the way to it and no others.
func TestAnEditLeavesOtherFoldersAsTheyWere(t *testing.T) {
	c := newOneLineCase(t)
	if code, out := c.run(t, c.one, "cp", "D/nf", "T:sub/"); code > 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	b, _ := os.ReadFile(c.one)
	for _, line := range strings.SplitAfter(string(c.oneText), "\n") {
		if strings.Contains(line, " other/ ") && !strings.Contains(string(b), line) {
			t.Errorf("other/ should keep its line\n%sin\n%s", line, b)
		}
	}
	if strings.Contains(string(b), " x ") || strings.Contains(string(b), " c ") {
		t.Errorf("other/ and sub/deep/ should stay one line:\n%s", b)
	}
}

// With a listing not local, a verb that needs it says so, exits 1, and
// changes nothing; one that doesn't need it goes on.
func TestAListingNotLocalStopsOnlyWhatNeedsIt(t *testing.T) {
	c := newOneLineCase(t)
	empty := filepath.Join(c.dir, "empty-store")
	if _, err := c4store.NewTreeStore(empty); err != nil {
		t.Fatal(err)
	}
	needs := [][]string{
		{"ls", "T:sub/"}, {"cat", "T:sub/b"}, {"cp", "D/nf", "T:sub/"}, {"cp", "D/L/", "T:"}, {"cp", "D/L/", "T:", "D/out/"},
		{"cp", "T:sub", "D/out"}, {"cp", "T:sub/b", "D/out"}, {"cp", "T:", "D/out/"}, {"cp", "T:sub", "D/x.c4m:"},
		{"mv", "T:top.txt", "T:sub/"}, {"mv", "T:sub/b", "T:other/"}, {"rm", "T:sub/b"}, {"mkdir", "T:sub/new"},
	}
	for _, store := range []struct{ value, words string }{{empty, "listing not local: c4"}, {"", "listing not local (no store configured): c4"}} {
		t.Setenv("C4_STORE", store.value)
		t.Setenv("HOME", filepath.Join(c.dir, "no-home"))
		for _, args := range needs {
			if store.value == "" && args[0] == "cp" && strings.HasPrefix(args[1], "D/") {
				continue // storing what is copied in needs a store first
			}
			c.reset(t)
			code, out := c.run(t, c.one, args...)
			if code != 1 || !strings.Contains(out, "sub/: "+store.words) {
				t.Errorf("%v: exit %d, want 1 and %q:\n%s", args, code, "sub/: "+store.words, out)
			}
			if b, _ := os.ReadFile(c.one); !bytes.Equal(b, c.oneText) {
				t.Errorf("%v changed the c4m:\n%s", args, b)
			}
			for _, p := range []string{"out", "x.c4m"} {
				if fileThere(filepath.Join(c.dir, p)) {
					t.Errorf("%v made %s", args, p)
					os.RemoveAll(filepath.Join(c.dir, p))
				}
			}
		}
	}
	t.Setenv("C4_STORE", empty)
	for _, args := range [][]string{{"ls", "T:"}, {"cp", "D/nf", "T:"}, {"mv", "T:sub", "T:sub2"}, {"rm", "-r", "T:sub"}, {"mkdir", "T:new"}, {"cp", "T:", "D/x.c4m:"}} {
		c.reset(t)
		if code, out := c.run(t, c.one, args...); code > 0 {
			t.Errorf("%v needs no listing: exit %d\n%s", args, code, out)
		}
	}
}

// A bundle of a c4m that gives folders as one line holds what they hold,
// and unpacks to the same files with standard tools and with c4sh.
func TestPoolBundlesWhatAOneLineFolderHolds(t *testing.T) {
	c := newOneLineCase(t)
	st, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{c.whole, c.one} {
		m, err := loadManifest(f)
		if err != nil {
			t.Fatal(err)
		}
		bundle := filepath.Join(c.dir, "bundle of "+filepath.Base(f))
		res, err := poolManifest(m, st, f, bundle)
		if err != nil || res.Missing != 0 {
			t.Fatalf("%s: %+v, %v", f, res, err)
		}
		out := filepath.Join(c.dir, "unpacked "+filepath.Base(f))
		os.Mkdir(out, 0755)
		cmd := exec.Command("sh", "./extract.sh", out)
		cmd.Dir = bundle
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("extract.sh: %v\n%s", err, b)
		}
		if got, want := onDisk(t, out), onDisk(t, filepath.Join(c.dir, "src")); got != want {
			t.Errorf("%s unpacks to\n%swant\n%s", filepath.Base(f), got, want)
		}
		// The c4m in the bundle can be used with the bundle's store alone.
		t.Setenv("C4_STORE", filepath.Join(bundle, "store"))
		if got := expanded(t, filepath.Join(bundle, filepath.Base(f))); got != string(c.wholeText) {
			t.Errorf("%s in its bundle describes\n%swant\n%s", filepath.Base(f), got, c.wholeText)
		}
		t.Setenv("C4_STORE", c.store)
	}

	// A listing that isn't local is counted missing.
	empty, _ := c4store.NewTreeStore(filepath.Join(c.dir, "empty-store"))
	m, _ := loadManifest(c.one)
	res, err := poolManifest(m, empty, c.one, filepath.Join(c.dir, "bundle of nothing"))
	if err != nil || res.Missing != 3 {
		t.Errorf("with nothing stored: %+v, %v; want top.txt and two listings missing", res, err)
	}
}
