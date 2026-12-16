package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Avalanche-io/c4"
	c4store "github.com/Avalanche-io/c4/store"
)

// cp onto files that already exist behaves as cp -R: it writes what the
// source names and never removes what the source doesn't name. A file it
// writes over is an overwrite, and the old bytes are kept in the store,
// and read back, before anything is written. A file's bytes are lost when
// its C4 ID appears among none of the files the source names (a file that
// can't be read has no C4 ID, so it is always lost); only lost bytes need
// keeping. With no store configured to keep them, the copy is refused
// before anything is written, naming each file. Through 1.0.27 a c4m copied
// onto a folder made the folder equal to it, removing every file the c4m
// doesn't name, and every overwritten file's bytes went with no copy kept,
// even with a store configured.

// keepFixture is a source tree T/ (a = "target-a", b = "new-b"), its c4m,
// a store holding its content, and a scratch HOME with no store in it.
type keepFixture struct {
	dir, store, c4m, src string
}

func newKeepFixture(t *testing.T) *keepFixture {
	t.Helper()
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	os.MkdirAll(home, 0o755)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("C4_CONTEXT", "")
	t.Setenv("C4_CWD", "")
	storePath := filepath.Join(dir, "store")
	if _, err := c4store.NewTreeStore(storePath); err != nil {
		t.Fatal(err)
	}
	t.Setenv("C4_STORE", storePath)
	withTestExit(t)

	src := filepath.Join(dir, "T")
	writeFiles(t, src, map[string]string{"a": "target-a", "b": "new-b"})
	settle(t, src)
	c4mPath := filepath.Join(dir, "T.c4m")
	captureTree(t, src, c4mPath)
	return &keepFixture{dir: dir, store: storePath, c4m: c4mPath, src: src}
}

// noStore leaves the run with no store configured.
func (f *keepFixture) noStore(t *testing.T) { t.Setenv("C4_STORE", "") }

// dest makes a destination folder holding a = "target-a" (the source's own
// bytes), b = "old-b" (which the source replaces with "new-b") and
// extra = "mine-only" (which the source doesn't name).
func (f *keepFixture) dest(t *testing.T, name string) string {
	t.Helper()
	d := filepath.Join(f.dir, name)
	os.RemoveAll(d)
	writeFiles(t, d, map[string]string{"a": "target-a", "b": "old-b", "extra": "mine-only"})
	settle(t, d)
	return d
}

// settle gives everything under root, and root, one fixed time, so two
// fixtures describe the same tree.
func settle(t *testing.T, root string) {
	t.Helper()
	when := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	var paths []string
	filepath.Walk(root, func(p string, _ os.FileInfo, err error) error {
		if err == nil {
			paths = append(paths, p)
		}
		return nil
	})
	for i := len(paths) - 1; i >= 0; i-- { // children before their folder
		if err := os.Chtimes(paths[i], when, when); err != nil {
			t.Fatal(err)
		}
	}
}

// stores reports whether the store holds content's bytes.
func (f *keepFixture) stores(t *testing.T, content string) bool {
	t.Helper()
	s, err := c4store.NewTreeStore(f.store)
	if err != nil {
		t.Fatal(err)
	}
	rc, err := s.Open(c4.Identify(strings.NewReader(content)))
	if err != nil {
		return false
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	return err == nil && string(b) == content
}

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// filesUnder is every regular file under root, by slash path, with its bytes.
func filesUnder(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		b, _ := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	return out
}

func sameFiles(t *testing.T, what string, got, want map[string]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: %d files %v, want %v", what, len(got), got, want)
		return
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %s = %q, want %q (all: %v)", what, k, got[k], v, got)
		}
	}
}

// stderrOf runs fn with os.Stderr captured and returns what it wrote and
// its exit code (-1 when it returned).
func stderrOf(t *testing.T, fn func()) (string, int) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stderr
	os.Stderr = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	code := catchExit(fn)
	os.Stderr = saved
	w.Close()
	return <-done, code
}

// The safety note's destination: extra stays, b is written and its old
// bytes are kept in the store first.
func TestCpOntoAFolderKeepsWhatTheC4mDoesNotName(t *testing.T) {
	f := newKeepFixture(t)
	d := f.dest(t, "D")
	writeFiles(t, d, map[string]string{"mine/deep.txt": "mine-deep"})
	stderr, code := stderrOf(t, func() { runCp([]string{f.c4m + ":", d + "/"}) })
	if code != -1 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	sameFiles(t, "D", filesUnder(t, d), map[string]string{
		"a": "target-a", "b": "new-b", "extra": "mine-only", "mine/deep.txt": "mine-deep",
	})
	if !f.stores(t, "old-b") {
		t.Error("b's old bytes are not in the store")
	}
}

// A file in the destination holding bytes the c4m wants under another name
// is copied, never moved: cp -R leaves the source name in place.
func TestCpOntoAFolderNeverMovesAFileAway(t *testing.T) {
	f := newKeepFixture(t)
	d := filepath.Join(f.dir, "D")
	writeFiles(t, d, map[string]string{"x": "new-b"})
	stderr, code := stderrOf(t, func() { runCp([]string{f.c4m + ":", d + "/"}) })
	if code != -1 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	sameFiles(t, "D", filesUnder(t, d), map[string]string{"a": "target-a", "b": "new-b", "x": "new-b"})
}

// With no store to keep b's old bytes, nothing is written and b is named.
func TestCpOntoAFolderWithNoStoreRefusesTheOverwrite(t *testing.T) {
	f := newKeepFixture(t)
	d := f.dest(t, "D")
	f.noStore(t)
	before := filesUnder(t, d)
	stderr, code := stderrOf(t, func() { runCp([]string{f.c4m + ":", d + "/"}) })
	if code != 1 {
		t.Fatalf("exit %d, want 1: %s", code, stderr)
	}
	sameFiles(t, "D", filesUnder(t, d), before)
	if !strings.Contains(stderr, filepath.Join(d, "b")) || !strings.Contains(stderr, "no store") {
		t.Errorf("stderr doesn't name %s and the missing store: %q", filepath.Join(d, "b"), stderr)
	}
}

// An overwritten file whose bytes the source holds under another name is
// not lost, so nothing needs keeping: a refusal with no store names only
// the file that is.
func TestCpLostIsBytesTheSourceHoldsNowhere(t *testing.T) {
	f := newKeepFixture(t)
	d := filepath.Join(f.dir, "D")
	writeFiles(t, d, map[string]string{"a": "target-a", "b": "target-a"})
	stderr, code := stderrOf(t, func() { runCp([]string{f.c4m + ":", d + "/"}) })
	if code != -1 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	sameFiles(t, "D", filesUnder(t, d), map[string]string{"a": "target-a", "b": "new-b"})

	// With no store, the extract is refused for want of one, and the files
	// it names as lost are only those whose bytes the c4m holds nowhere:
	// b holding a's bytes is not among them, b holding its own is.
	f.noStore(t)
	for _, tc := range []struct {
		b     string
		named bool
	}{{"target-a", false}, {"old-b", true}} {
		d := filepath.Join(f.dir, "D3")
		os.RemoveAll(d)
		writeFiles(t, d, map[string]string{"b": tc.b})
		stderr, code := stderrOf(t, func() { runCp([]string{f.c4m + ":", d + "/"}) })
		if code != 1 {
			t.Errorf("no store, D/b = %q: exit %d, want 1", tc.b, code)
		}
		if named := strings.Contains(stderr, filepath.Join(d, "b")); named != tc.named {
			t.Errorf("no store, D/b = %q: b named %v, want %v: %s", tc.b, named, tc.named, stderr)
		}
	}

	// several destinations need no store at all, so there the rule shows
	// alone: b holding a's bytes proceeds, b holding its own refuses.
	for _, tc := range []struct {
		b    string
		code int
	}{{"target-a", -1}, {"old-b", 1}} {
		d, e := filepath.Join(f.dir, "D2"), filepath.Join(f.dir, "E2")
		os.RemoveAll(d)
		os.RemoveAll(e)
		writeFiles(t, d, map[string]string{"b": tc.b})
		stderr, code := stderrOf(t, func() { runCp([]string{f.src + "/", d + "/", e + "/"}) })
		if code != tc.code {
			t.Errorf("D/b = %q: exit %d, want %d: %s", tc.b, code, tc.code, stderr)
		}
	}
}

// A file that can't be read can't be kept, so writing over it is refused,
// store or not, before anything is written: a file the copy would
// only add (a, here missing) is not written either.
func TestCpRefusesToWriteOverAFileItCannotRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a file its owner can't read")
	}
	f := newKeepFixture(t)
	d := f.dest(t, "D")
	os.Remove(filepath.Join(d, "a"))
	os.Chmod(filepath.Join(d, "b"), 0)
	t.Cleanup(func() { os.Chmod(filepath.Join(d, "b"), 0o644) })
	stderr, code := stderrOf(t, func() { runCp([]string{f.c4m + ":", d + "/"}) })
	if code != 1 {
		t.Fatalf("exit %d, want 1: %s", code, stderr)
	}
	os.Chmod(filepath.Join(d, "b"), 0o644)
	sameFiles(t, "D", filesUnder(t, d), map[string]string{"b": "old-b", "extra": "mine-only"})
	if !strings.Contains(stderr, filepath.Join(d, "b")) {
		t.Errorf("stderr doesn't name b: %q", stderr)
	}
}

// One file named outright, and one copied into a folder: the same rule.
func TestCpOneFileKeepsTheBytesItOverwrites(t *testing.T) {
	for _, into := range []bool{false, true} {
		f := newKeepFixture(t)
		d := f.dest(t, "D")
		dst := filepath.Join(d, "b")
		if into {
			dst = d + "/"
		}
		stderr, code := stderrOf(t, func() { runCp([]string{f.c4m + ":b", dst}) })
		if code != -1 {
			t.Fatalf("into=%v: exit %d: %s", into, code, stderr)
		}
		sameFiles(t, "D", filesUnder(t, d), map[string]string{"a": "target-a", "b": "new-b", "extra": "mine-only"})
		if !f.stores(t, "old-b") {
			t.Errorf("into=%v: b's old bytes are not in the store", into)
		}

		d = f.dest(t, "D")
		if into {
			dst = d + "/"
		}
		f.noStore(t)
		stderr, code = stderrOf(t, func() { runCp([]string{f.c4m + ":b", dst}) })
		if code != 1 {
			t.Errorf("into=%v, no store: exit %d, want 1", into, code)
		}
		sameFiles(t, "D", filesUnder(t, d), map[string]string{"a": "target-a", "b": "old-b", "extra": "mine-only"})
		if !strings.Contains(stderr, filepath.Join(d, "b")) || !strings.Contains(stderr, "no store") {
			t.Errorf("into=%v: stderr doesn't name b and the missing store: %q", into, stderr)
		}
	}
}

// Several destinations: each overwrite is kept first; with no store, no
// destination is touched.
func TestCpToSeveralDestinationsKeepsWhatItOverwrites(t *testing.T) {
	f := newKeepFixture(t)
	d, e := f.dest(t, "D"), f.dest(t, "E")
	out := filepath.Join(f.dir, "X.c4m")
	stderr, code := stderrOf(t, func() { runCp([]string{f.src + "/", out + ":", d + "/", e + "/"}) })
	if code != -1 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	for _, dir := range []string{d, e} {
		sameFiles(t, dir, filesUnder(t, dir), map[string]string{"a": "target-a", "b": "new-b", "extra": "mine-only"})
	}
	if !f.stores(t, "old-b") {
		t.Error("b's old bytes are not in the store")
	}

	d, e = f.dest(t, "D"), f.dest(t, "E")
	n := filepath.Join(f.dir, "E-new")
	f.noStore(t)
	stderr, code = stderrOf(t, func() { runCp([]string{f.src + "/", d + "/", e + "/", n + "/"}) })
	if code != 1 {
		t.Fatalf("no store: exit %d, want 1: %s", code, stderr)
	}
	for _, dir := range []string{d, e} {
		sameFiles(t, dir, filesUnder(t, dir), map[string]string{"a": "target-a", "b": "old-b", "extra": "mine-only"})
	}
	if _, err := os.Stat(n); !os.IsNotExist(err) {
		t.Errorf("E-new was made: %v", err)
	}
	if !strings.Contains(stderr, filepath.Join(d, "b")) || !strings.Contains(stderr, filepath.Join(e, "b")) || !strings.Contains(stderr, "no store") {
		t.Errorf("stderr doesn't name b and the missing store: %q", stderr)
	}
}

// A copy to several destinations that fails after a kept file was cleared
// names the path and the C4 ID its old bytes are kept under, and the store
// gives them back.
func TestCpToSeveralDestinationsNamesWhatItClearedWhenItFails(t *testing.T) {
	f := newKeepFixture(t)
	writeFiles(t, f.src, map[string]string{"sub/c": "c"})
	d := f.dest(t, "D")
	e := filepath.Join(f.dir, "E")
	writeFiles(t, e, map[string]string{"sub": "a file where the source has a folder"})
	stderr, code := stderrOf(t, func() { runCp([]string{f.src + "/", d + "/", e + "/"}) })
	if code == -1 || code == 0 {
		t.Fatalf("exit %d, want a failure: %s", code, stderr)
	}
	id := c4.Identify(strings.NewReader("old-b")).String()
	if !strings.Contains(stderr, filepath.Join(d, "b")) || !strings.Contains(stderr, id) {
		t.Errorf("stderr doesn't name %s and %s: %q", filepath.Join(d, "b"), id, stderr)
	}
	if !f.stores(t, "old-b") {
		t.Error("the store doesn't give back b's old bytes")
	}
}

// lyingStore takes every Put and gives back other bytes for every Open.
type lyingStore struct{}

func (lyingStore) Has(c4.ID) bool { return false }
func (lyingStore) Put(r io.Reader) (c4.ID, error) {
	b, err := io.ReadAll(r)
	return c4.Identify(strings.NewReader(string(b))), err
}
func (lyingStore) Open(c4.ID) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("other bytes")), nil
}
func (lyingStore) Create(c4.ID) (io.WriteCloser, error) { return nil, os.ErrInvalid }
func (lyingStore) Remove(c4.ID) error                   { return os.ErrInvalid }

// A file is kept only once the store gives its bytes back: a store that
// takes them and then serves other bytes refuses the copy.
func TestCpKeepsAFileOnlyWhenTheStoreGivesItBack(t *testing.T) {
	withTestExit(t)
	p := filepath.Join(t.TempDir(), "b")
	writeFiles(t, filepath.Dir(p), map[string]string{"b": "old-b"})
	lost := lostBytes([]string{p}, nil)
	if len(lost) != 1 {
		t.Fatalf("lost = %v", lost)
	}
	stderr, code := stderrOf(t, func() { keepLost(lyingStore{}, lost) })
	if code != 1 || !strings.Contains(stderr, p) {
		t.Errorf("exit %d, stderr %q: want 1, naming %s", code, stderr, p)
	}
}
