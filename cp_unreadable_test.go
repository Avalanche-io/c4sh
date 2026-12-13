package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A capture from a folder holding something that can't be read is refused,
// exit 2, naming it, with nothing stored and no destination touched, as
// c4 patch SRC/ DEST/ refuses it. Through 1.0.26 an unreadable file was
// left out (single destination: the c4m kept folder values that counted
// it), an unlistable folder was left out of a multi-destination copy, and
// a file that failed to store left a c4m naming content the store lacked;
// each exit 0.

type cpRun struct {
	code   int
	stderr string
}

func runCpCaptured(t *testing.T, args ...string) cpRun {
	t.Helper()
	withTestExit(t)
	r, w, _ := os.Pipe()
	orig := os.Stderr
	os.Stderr = w
	code := catchExit(func() { runCp(args) })
	w.Close()
	os.Stderr = orig
	msg, _ := io.ReadAll(r)
	return cpRun{code, string(msg)}
}

// cpUnreadableTree makes src holding a.txt, u.txt and locked/s.txt, with
// the store at store/, and returns the folder holding them.
func cpUnreadableTree(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a file mode the user can't read past")
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	for _, d := range []string{home, filepath.Join(dir, "store"), filepath.Join(dir, "src", "locked")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{"a.txt": "a\n", "u.txt": "u\n", "locked/s.txt": "s\n"} {
		if err := os.WriteFile(filepath.Join(dir, "src", filepath.FromSlash(name)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("C4_STORE", filepath.Join(dir, "store"))
	t.Setenv("C4_CONTEXT", "")
	t.Cleanup(func() {
		os.Chmod(filepath.Join(dir, "src", "u.txt"), 0o644)
		os.Chmod(filepath.Join(dir, "src", "locked"), 0o755)
		os.Chmod(filepath.Join(dir, "store"), 0o755)
	})
	return dir
}

func storeObjects(t *testing.T, store string) int {
	t.Helper()
	n := 0
	filepath.Walk(store, func(_ string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() {
			n++
		}
		return nil
	})
	return n
}

func wantRefused(t *testing.T, got cpRun, want ...string) {
	t.Helper()
	if got.code != 2 {
		t.Errorf("exit %d, want 2; stderr %q", got.code, got.stderr)
	}
	for _, w := range want {
		if !strings.Contains(got.stderr, w) {
			t.Errorf("stderr %q lacks %q", got.stderr, w)
		}
	}
}

func TestCpCapture_UnreadableFileRefused_SingleDestination(t *testing.T) {
	dir := cpUnreadableTree(t)
	src := filepath.Join(dir, "src")

	// An existing c4m, captured by c4sh while everything was readable.
	old := filepath.Join(dir, "old.c4m")
	if got := runCpCaptured(t, src+"/", old+":"); got.code != -1 {
		t.Fatalf("first capture: exit %d: %s", got.code, got.stderr)
	}
	before, err := os.ReadFile(old)
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(filepath.Join(dir, "store"), 0o755)
	os.RemoveAll(filepath.Join(dir, "store"))
	os.MkdirAll(filepath.Join(dir, "store"), 0o755)

	os.Chmod(filepath.Join(src, "u.txt"), 0)

	fresh := filepath.Join(dir, "new.c4m")
	got := runCpCaptured(t, src+"/", fresh+":")
	wantRefused(t, got, "1 file couldn't be read: u.txt;", "new.c4m is untouched")
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Errorf("%s was written (stat: %v)", fresh, err)
	}

	// The existing c4m is left byte for byte as it was.
	got = runCpCaptured(t, src+"/", old+":")
	wantRefused(t, got, "1 file couldn't be read: u.txt;")
	if after, _ := os.ReadFile(old); string(after) != string(before) {
		t.Errorf("old.c4m changed:\n%s", after)
	}
	if n := storeObjects(t, filepath.Join(dir, "store")); n != 0 {
		t.Errorf("the store holds %d objects; want none", n)
	}
}

func TestCpCapture_UnreadableRefused_MultiDestination(t *testing.T) {
	for name, c := range map[string]struct {
		lock []string
		want string
	}{
		"unreadable file":   {[]string{"u.txt"}, "1 file couldn't be read: u.txt;"},
		"unlistable folder": {[]string{"locked"}, "1 entry couldn't be read: locked/;"},
		"both":              {[]string{"u.txt", "locked"}, "2 entries couldn't be read: locked/, u.txt;"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := cpUnreadableTree(t)
			src := filepath.Join(dir, "src")
			for _, p := range c.lock {
				os.Chmod(filepath.Join(src, p), 0)
			}
			c4mPath := filepath.Join(dir, "y.c4m")
			copyDir := filepath.Join(dir, "copy")
			got := runCpCaptured(t, src+"/", c4mPath+":", copyDir+"/")
			wantRefused(t, got, c.want, "no destination was touched")
			for _, p := range []string{c4mPath, copyDir} {
				if _, err := os.Stat(p); !os.IsNotExist(err) {
					t.Errorf("%s was made (stat: %v)", p, err)
				}
			}
			if n := storeObjects(t, filepath.Join(dir, "store")); n != 0 {
				t.Errorf("the store holds %d objects; want none", n)
			}
		})
	}
}

// A file that can't be stored leaves the c4m unwritten, after the store
// pass has tried every file.
func TestCpCapture_StoreFailureLeavesTheC4mUnwritten(t *testing.T) {
	dir := cpUnreadableTree(t)
	src := filepath.Join(dir, "src")
	os.Chmod(filepath.Join(dir, "store"), 0o555)

	c4mPath := filepath.Join(dir, "y.c4m")
	got := runCpCaptured(t, src+"/", c4mPath+":")
	wantRefused(t, got, "3 files couldn't be stored as scanned: a.txt, locked/s.txt, u.txt;", "y.c4m is untouched")
	if _, err := os.Stat(c4mPath); !os.IsNotExist(err) {
		t.Errorf("%s was written (stat: %v)", c4mPath, err)
	}
}

// With everything readable, both forms copy as before.
func TestCpCapture_ReadableTreeUnchanged(t *testing.T) {
	dir := cpUnreadableTree(t)
	src := filepath.Join(dir, "src")

	single := filepath.Join(dir, "single.c4m")
	if got := runCpCaptured(t, src+"/", single+":"); got.code != -1 {
		t.Fatalf("single destination: exit %d: %s", got.code, got.stderr)
	}
	text, err := os.ReadFile(single)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{" a.txt ", " u.txt ", " locked/ ", " s.txt "} {
		if !strings.Contains(string(text), name) {
			t.Errorf("single.c4m lacks %q:\n%s", name, text)
		}
	}

	c4mPath := filepath.Join(dir, "y.c4m")
	copyDir := filepath.Join(dir, "copy")
	if got := runCpCaptured(t, src+"/", c4mPath+":", copyDir+"/"); got.code != -1 {
		t.Fatalf("multi-destination: exit %d: %s", got.code, got.stderr)
	}
	for _, p := range []string{"a.txt", "u.txt", "locked/s.txt"} {
		if _, err := os.Stat(filepath.Join(copyDir, filepath.FromSlash(p))); err != nil {
			t.Errorf("copy lacks %s: %v", p, err)
		}
	}
}
