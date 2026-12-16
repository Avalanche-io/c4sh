package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// c4sh cp copies a folder by one rule on every platform:
//   - a source folder named WITHOUT a trailing slash is copied as itself:
//     into a destination folder that exists it lands under its own name
//     (D/a/b/...), as BSD and GNU cp -R both do;
//   - named WITH a trailing slash, its CONTENTS are copied, as BSD cp and
//     rsync do (GNU cp ignores the slash);
//   - a destination that doesn't exist becomes the copy, under that name.
// Through 1.0.27 a folder named without a slash had its contents copied
// into an existing destination, one level too high, rc 0, in every
// direction: c4sh cp T.c4m:a/b D/a/ wrote D/a/f.txt and D/a/g.txt.
//
// The source tree is a/b/{f.txt,g.txt}; the destination holds a/keep.txt.
// Each row's result is written out here, not taken from whatever cp the
// runner has. On a Mac the folder-to-folder rows are also compared with
// /bin/cp -R.

type folderRow struct {
	src, dst string   // the source folder as spelled, the destination
	want     []string // the destination's paths afterwards
}

var folderRows = []folderRow{
	{"a/b", "a/", []string{"a/", "a/b/", "a/b/f.txt", "a/b/g.txt", "a/keep.txt"}},
	{"a/b", "a", []string{"a/", "a/b/", "a/b/f.txt", "a/b/g.txt", "a/keep.txt"}},
	{"a/b/", "a/", []string{"a/", "a/f.txt", "a/g.txt", "a/keep.txt"}},
	{"a/b/", "a", []string{"a/", "a/f.txt", "a/g.txt", "a/keep.txt"}},
	{"a/b", "a/new", []string{"a/", "a/keep.txt", "a/new/", "a/new/f.txt", "a/new/g.txt"}},
	{"a/b/", "a/new", []string{"a/", "a/keep.txt", "a/new/", "a/new/f.txt", "a/new/g.txt"}},
	{"a/b", "a/new/", []string{"a/", "a/keep.txt", "a/new/", "a/new/f.txt", "a/new/g.txt"}},
}

// folderFixture makes the source tree T, its c4m T.c4m (content stored),
// and returns the scratch folder. The store is C4_STORE.
func folderFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "T", "a", "b"), 0o755)
	os.WriteFile(filepath.Join(dir, "T", "a", "b", "f.txt"), []byte("f"), 0o644)
	os.WriteFile(filepath.Join(dir, "T", "a", "b", "g.txt"), []byte("g"), 0o644)
	t.Setenv("C4_STORE", filepath.Join(dir, "store"))
	t.Setenv("C4_CONTEXT", "")
	captureTree(t, filepath.Join(dir, "T"), filepath.Join(dir, "T.c4m"))
	return dir
}

// destFolder makes D holding a/keep.txt, fresh.
func destFolder(t *testing.T, dir string) string {
	t.Helper()
	d := filepath.Join(dir, "D")
	os.RemoveAll(d)
	os.MkdirAll(filepath.Join(d, "a"), 0o755)
	os.WriteFile(filepath.Join(d, "a", "keep.txt"), []byte("k"), 0o644)
	return d
}

// destC4m makes D.c4m, a capture of D, fresh.
func destC4m(t *testing.T, dir string) string {
	t.Helper()
	d := destFolder(t, dir)
	p := filepath.Join(dir, "D.c4m")
	captureTree(t, d, p)
	return p
}

func folderPaths(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || p == root {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if info.IsDir() {
			rel += "/"
		}
		out = append(out, rel)
		return nil
	})
	sort.Strings(out)
	return out
}

func c4mPaths(t *testing.T, path string) []string {
	t.Helper()
	m, err := loadManifest(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range m.Entries {
		out = append(out, m.EntryPath(e))
	}
	sort.Strings(out)
	return out
}

func samePaths(t *testing.T, how string, got, want []string) {
	t.Helper()
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("%s:\n  got  %v\n  want %v", how, got, want)
	}
}

func runCpOK(t *testing.T, args ...string) {
	t.Helper()
	if code := catchExit(func() { runCp(args) }); code != -1 {
		t.Fatalf("c4sh cp %v: exit %d", args, code)
	}
}

func TestCpFolderRule(t *testing.T) {
	dir := folderFixture(t)
	withTestExit(t)
	tc4m := filepath.Join(dir, "T.c4m")
	for _, r := range folderRows {
		name := r.src + " into " + r.dst
		t.Run("c4m to folder: "+name, func(t *testing.T) {
			d := destFolder(t, dir)
			runCpOK(t, tc4m+":"+r.src, filepath.Join(d, filepath.FromSlash(r.dst)))
			samePaths(t, "D", folderPaths(t, d), r.want)
		})
		t.Run("c4m to c4m: "+name, func(t *testing.T) {
			dm := destC4m(t, dir)
			runCpOK(t, tc4m+":"+r.src, dm+":"+r.dst)
			samePaths(t, "D.c4m", c4mPaths(t, dm), r.want)
		})
		t.Run("folder to c4m: "+name, func(t *testing.T) {
			dm := destC4m(t, dir)
			src := filepath.Join(dir, "T", filepath.FromSlash(strings.TrimSuffix(r.src, "/")))
			if strings.HasSuffix(r.src, "/") {
				src += "/"
			}
			runCpOK(t, src, dm+":"+r.dst)
			samePaths(t, "D.c4m", c4mPaths(t, dm), r.want)
		})
		t.Run("several destinations: "+name, func(t *testing.T) {
			dm := destC4m(t, dir) // also makes D, a fresh folder
			d := filepath.Join(dir, "D")
			src := filepath.Join(dir, "T", filepath.FromSlash(strings.TrimSuffix(r.src, "/")))
			if strings.HasSuffix(r.src, "/") {
				src += "/"
			}
			runCpOK(t, src, dm+":"+r.dst, filepath.Join(d, filepath.FromSlash(r.dst)))
			samePaths(t, "D.c4m", c4mPaths(t, dm), r.want)
			samePaths(t, "D", folderPaths(t, d), r.want)
		})
		if runtime.GOOS == "darwin" {
			t.Run("/bin/cp -R agrees: "+name, func(t *testing.T) {
				d := destFolder(t, dir)
				src := filepath.Join(dir, "T", filepath.FromSlash(strings.TrimSuffix(r.src, "/")))
				if strings.HasSuffix(r.src, "/") {
					src += "/"
				}
				if out, err := exec.Command("/bin/cp", "-R", src, filepath.Join(d, filepath.FromSlash(r.dst))).CombinedOutput(); err != nil {
					t.Fatalf("/bin/cp -R: %v\n%s", err, out)
				}
				samePaths(t, "/bin/cp -R", folderPaths(t, d), r.want)
			})
		}
	}
}

// A folder copied as itself into a c4m keeps its own mode and stated time,
// as the folder a copy creates for a missing destination does.
func TestCpFolderAsItselfKeepsItsLine(t *testing.T) {
	dir := folderFixture(t)
	withTestExit(t)
	src, err := loadManifest(filepath.Join(dir, "T.c4m"))
	if err != nil {
		t.Fatal(err)
	}
	b := src.GetEntry("a/b/")
	dm := destC4m(t, dir)
	runCpOK(t, filepath.Join(dir, "T.c4m")+":a/b", dm+":a/")
	m, err := loadManifest(dm)
	if err != nil {
		t.Fatal(err)
	}
	got := m.GetEntry("a/b/")
	if got == nil {
		t.Fatal("a/b/ is not in the result")
	}
	if got.Mode != b.Mode || !got.Timestamp.Equal(b.Timestamp) {
		t.Errorf("a/b/ is %v %v, want the source's %v %v", got.Mode, got.Timestamp, b.Mode, b.Timestamp)
	}
}

// The root of a c4m as the destination: an existing c4m is a folder that
// exists, so a folder named without a slash lands under its own name; a
// c4m that doesn't exist becomes the copy. Named with a slash, the contents
// go to the root either way.
func TestCpFolderRuleAtTheRoot(t *testing.T) {
	dir := folderFixture(t)
	withTestExit(t)
	b := filepath.Join(dir, "T", "a", "b")
	cases := []struct {
		name, src string
		exists    bool
		want      []string
	}{
		{"into an existing c4m", b, true, []string{"a/", "a/keep.txt", "b/", "b/f.txt", "b/g.txt"}},
		{"into a new c4m", b, false, []string{"f.txt", "g.txt"}},
		{"contents into an existing c4m", b + "/", true, []string{"a/", "a/keep.txt", "f.txt", "g.txt"}},
		{"contents into a new c4m", b + "/", false, []string{"f.txt", "g.txt"}},
	}
	for _, c := range cases {
		t.Run("folder to c4m, "+c.name, func(t *testing.T) {
			dm := destC4m(t, dir)
			if !c.exists {
				os.Remove(dm)
			}
			runCpOK(t, c.src, dm+":")
			samePaths(t, "D.c4m", c4mPaths(t, dm), c.want)
		})
		t.Run("c4m to c4m, "+c.name, func(t *testing.T) {
			dm := destC4m(t, dir)
			if !c.exists {
				os.Remove(dm)
			}
			sub := "a/b"
			if strings.HasSuffix(c.src, "/") {
				sub += "/"
			}
			runCpOK(t, filepath.Join(dir, "T.c4m")+":"+sub, dm+":")
			samePaths(t, "D.c4m", c4mPaths(t, dm), c.want)
		})
	}
}

// Inside a c4m (C4_CONTEXT set), a source spelled with a trailing slash
// keeps it, so the README's `cp shots/ delivery.c4m:shots/` copies the
// contents on every run. Resolving the path cleans the slash away, and
// without keeping it a second run made shots/shots/.
func TestCpInContextKeepsTheTrailingSlash(t *testing.T) {
	dir := folderFixture(t)
	withTestExit(t)
	t.Setenv("C4_CONTEXT", filepath.Join(dir, "T.c4m"))
	t.Setenv("C4_CWD", "/")
	out := filepath.Join(dir, "out.c4m")
	want := []string{"b/", "b/f.txt", "b/g.txt"}
	for run := 1; run <= 2; run++ {
		runCpOK(t, "a/", out+":")
		samePaths(t, "out.c4m after run "+string(rune('0'+run)), c4mPaths(t, out), want)
	}
}
