package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Avalanche-io/c4/c4m"
	"github.com/Avalanche-io/c4/reconcile"
	c4store "github.com/Avalanche-io/c4/store"
)

// A file copied from one c4m into a folder of another is written under the
// folder asked for, one level below it, whatever depth it had in the
// source. No other line of the destination changes except the folders
// above it, whose size and C4 ID are re-derived. Through 1.0.26 the file
// went at the destination's end and read back under its last folder; after
// placement was fixed it kept its source depth, read back in another
// folder, and could replace that folder's file of the same name.

// copiedBytes is the content of every file copied in these tests.
const copiedBytes = "NEW-BYTES\n"

// writeTree writes files (slash path → content) under root and sets every
// time to editTime.
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, body := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	pinTimes(t, root)
}

// readTree returns every regular file under root as slash path → content.
func readTree(t *testing.T, root string) map[string]string {
	t.Helper()
	got := map[string]string{}
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		if !fi.Mode().IsRegular() {
			return nil
		}
		b, _ := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		got[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	return got
}

// c4mLines decodes the c4m text and returns each entry's full path beside
// the line that states it.
func c4mLines(t *testing.T, text string) (paths, lines []string) {
	t.Helper()
	m, err := c4m.NewDecoder(strings.NewReader(text)).Decode()
	if err != nil {
		t.Fatalf("decode: %v\n%s", err, text)
	}
	lines = strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) != len(m.Entries) {
		t.Fatalf("%d lines for %d entries:\n%s", len(lines), len(m.Entries), text)
	}
	for _, e := range m.Entries {
		paths = append(paths, m.EntryPath(e))
	}
	return paths, lines
}

// fileCopy is one copy of a file from src.c4m into dst.c4m.
type fileCopy struct {
	srcFiles, dstFiles map[string]string // the two trees, scanned to make the c4m files
	src, dst           string            // the file in the source, the folder in the destination
}

// checkFileCopy copies fc.src into fc.dst with c4sh cp and checks the
// result four ways: the paths it lists, its lines against the
// destination's, what it materialises, and a rescan of the same copy made
// on disk.
func checkFileCopy(t *testing.T, fc fileCopy) {
	t.Helper()
	dir := t.TempDir()
	storePath := filepath.Join(dir, "store")
	c4store.NewTreeStore(storePath)
	t.Setenv("C4_STORE", storePath)
	t.Setenv("C4_CONTEXT", "")
	withTestExit(t)

	srcTree, dstTree := filepath.Join(dir, "srct"), filepath.Join(dir, "dstt")
	writeTree(t, srcTree, fc.srcFiles)
	writeTree(t, dstTree, fc.dstFiles)
	srcC4m, dstC4m := filepath.Join(dir, "s.c4m"), filepath.Join(dir, "d.c4m")
	captureTree(t, srcTree, srcC4m)
	before := captureTree(t, dstTree, dstC4m)

	if code := catchExit(func() { runCp([]string{srcC4m + ":" + fc.src, dstC4m + ":" + fc.dst}) }); code != -1 {
		t.Fatalf("cp: exit %d", code)
	}
	b, err := os.ReadFile(dstC4m)
	if err != nil {
		t.Fatal(err)
	}
	after := string(b)

	dst := strings.Trim(fc.dst, "/") + "/"
	want := dst + filepath.Base(fc.src)
	// The folder asked for and every folder above it, as c4m paths.
	ancestors := map[string]bool{}
	for p := dst; p != ""; {
		ancestors[p] = true
		i := strings.LastIndex(strings.TrimSuffix(p, "/"), "/")
		p = p[:i+1]
	}

	// 1. The paths: the destination's, the file under the folder asked
	// for, and the folders the copy had to create. Nothing else.
	beforePaths, beforeLines := c4mLines(t, before)
	afterPaths, afterLines := c4mLines(t, after)
	wantPaths := map[string]bool{want: true}
	for _, p := range beforePaths {
		wantPaths[p] = true
	}
	for p := range ancestors {
		wantPaths[p] = true
	}
	gotPaths := map[string]bool{}
	for _, p := range afterPaths {
		if gotPaths[p] {
			t.Errorf("%s is listed twice", p)
		}
		gotPaths[p] = true
	}
	if !gotPaths[want] {
		t.Errorf("%s is not listed", want)
	}
	if !sameKeys(gotPaths, wantPaths) {
		t.Errorf("paths after the copy:\n%s\nwant:\n%s", sortedKeys(gotPaths), sortedKeys(wantPaths))
	}

	// 2. Every other line is unchanged, in the same order. Only the copied
	// file's line (and the one it replaces) and the lines of the folder
	// asked for and its ancestors may differ.
	keep := func(paths, lines []string) []string {
		var kept []string
		for i, p := range paths {
			if p != want && !ancestors[p] {
				kept = append(kept, lines[i])
			}
		}
		return kept
	}
	if b, a := keep(beforePaths, beforeLines), keep(afterPaths, afterLines); strings.Join(b, "\n") != strings.Join(a, "\n") {
		t.Errorf("lines other than the copy and its folders changed:\nbefore:\n%s\nafter:\n%s", strings.Join(b, "\n"), strings.Join(a, "\n"))
	}

	// 3. Materialised, the file is where it was asked to go, and every
	// other file holds the destination's bytes.
	m, err := c4m.NewDecoder(strings.NewReader(after)).Decode()
	if err != nil {
		t.Fatal(err)
	}
	store, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	r := reconcile.New(reconcile.WithSource(store))
	plan, err := r.Plan(m, out)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if res, err := r.Apply(plan, out); err != nil || len(res.Errors) > 0 {
		t.Fatalf("apply: %v %v", err, res.Errors)
	}
	wantFiles := map[string]string{}
	for p, body := range fc.dstFiles {
		wantFiles[p] = body
	}
	wantFiles[want] = copiedBytes
	gotFiles := readTree(t, out)
	for p, body := range wantFiles {
		if gotFiles[p] != body {
			t.Errorf("materialised %s = %q, want %q", p, gotFiles[p], body)
		}
	}
	for p := range gotFiles {
		if _, ok := wantFiles[p]; !ok {
			t.Errorf("materialised a file nobody copied: %s = %q", p, gotFiles[p])
		}
	}

	// 4. The c4m equals a rescan of the same copy made on disk, so the
	// re-derived folders carry a scan's sizes and C4 IDs. The time of a
	// folder the copy creates is taken as cp writes it (what that time
	// should be is an open question, not this test's), so the disk copy
	// is given the same time before the rescan.
	if err := copyInto(filepath.Join(srcTree, filepath.FromSlash(fc.src)), filepath.Join(dstTree, filepath.FromSlash(dst))); err != nil {
		t.Fatal(err)
	}
	pinTimes(t, dstTree)
	for _, e := range m.Entries {
		p := m.EntryPath(e)
		if !e.IsDir() || !ancestors[p] || hasPrefix(fc.dstFiles, p) {
			continue
		}
		ts := e.Timestamp
		if ts.Equal(c4m.NullTimestamp()) {
			ts = time.Unix(0, 0)
		}
		if err := os.Chtimes(filepath.Join(dstTree, filepath.FromSlash(p)), ts, ts); err != nil {
			t.Fatal(err)
		}
	}
	if rescan := captureTree(t, dstTree, filepath.Join(dir, "rescan.c4m")); after != rescan {
		t.Errorf("c4sh cp:\n%s\nrescan of the same copy:\n%s", after, rescan)
	}
}

// hasPrefix reports whether any of files lies under the folder p, so the
// folder existed in the destination before the copy.
func hasPrefix(files map[string]string, p string) bool {
	for f := range files {
		if strings.HasPrefix(f, p) {
			return true
		}
	}
	return false
}

func sameKeys(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

func sortedKeys(m map[string]bool) string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return strings.Join(ks, "\n")
}

// srcAtDepth returns a source tree holding f.txt at depth d (d folders
// above it), beside a root file, and f.txt's path.
func srcAtDepth(d int) (map[string]string, string) {
	p := ""
	for i := 1; i <= d; i++ {
		p += "p" + string(rune('0'+i)) + "/"
	}
	return map[string]string{"top.txt": "top\n", p + "f.txt": copiedBytes}, p + "f.txt"
}

// dstFiles is a destination with an existing folder, a nested one, and a
// last folder holding a deeper tree, where a misplaced line would land.
var dstFiles = map[string]string{
	"other/o.txt":     "other\n",
	"a/a.txt":         "a\n",
	"a/b/c/c.txt":     "c\n",
	"zzz/last.txt":    "last\n",
	"zzz/p1/f.txt":    "zzz one\n",
	"zzz/in/deep.txt": "deep\n",
}

func TestCpAFileIntoAC4mLandsUnderTheFolderAsked(t *testing.T) {
	for _, depth := range []int{1, 3, 5} {
		for _, dst := range []struct{ name, folder string }{
			{"a new folder", "fresh/"},
			{"an existing folder", "other/"},
			{"an existing nested folder", "a/b/c/"},
		} {
			t.Run(dst.name+" from depth "+string(rune('0'+depth)), func(t *testing.T) {
				src, file := srcAtDepth(depth)
				checkFileCopy(t, fileCopy{srcFiles: src, dstFiles: dstFiles, src: file, dst: dst.folder})
			})
		}
	}
}

// A file copied into a folder that holds a file of the same name replaces
// it, as cp -R does on disk and as 1.0.26 did when the line landed there.
func TestCpAFileIntoAC4mReplacesAFileOfTheSameName(t *testing.T) {
	for _, depth := range []int{1, 3, 5} {
		t.Run("from depth "+string(rune('0'+depth)), func(t *testing.T) {
			src, file := srcAtDepth(depth)
			dst := map[string]string{}
			for p, body := range dstFiles {
				dst[p] = body
			}
			dst["other/f.txt"] = "original\n"
			checkFileCopy(t, fileCopy{srcFiles: src, dstFiles: dst, src: file, dst: "other/"})
		})
	}
}

// The setup both measurements of the defect used: on the release line the
// copy replaced zzz/a/b/d.txt's bytes; on the released 1.0.26 it was listed
// as zzz/d.txt. It belongs at other/d.txt.
func TestCpAFileIntoAC4mTheMeasuredSetup(t *testing.T) {
	checkFileCopy(t, fileCopy{
		srcFiles: map[string]string{"top/mid/deep/d.txt": copiedBytes},
		dstFiles: map[string]string{"other/o.txt": "other\n", "zzz/a/b/d.txt": "original\n"},
		src:      "top/mid/deep/d.txt",
		dst:      "other/",
	})
}
