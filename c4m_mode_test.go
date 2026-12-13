//go:build !windows
// +build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every c4sh verb that rewrites a c4m (mv, rm, mkdir, cp into a c4m)
// writes it beside and renames it over the old one. Through 1.0.26 the new
// file kept the temporary file's mode, 0600, so any edit made a shared c4m
// unreadable to its group and others, and a c4m c4sh created came out 0600
// too; and a read-only c4m was replaced, since a rename needs only its
// folder writable, and came out 0600. Now an edited c4m keeps its own mode,
// a new one gets the mode a shell's > would give it (0666 less the umask),
// and a c4m that can't be written is refused, left exactly as it was.

type modeRun struct {
	*baseRun
	c4m string
}

func newModeRun(t *testing.T) *modeRun {
	t.Helper()
	r := newBaseRun(t)
	tree := filepath.Join(r.dir, "tree")
	writeTree(t, tree, map[string]string{"a.txt": "a\n", "sub/b.txt": "b\n", "other/c.txt": "c\n"})
	if out, code := r.run(t, []string{"C4_STORE=" + filepath.Join(r.dir, "store")}, "cp", "tree/", "x.c4m:"); code != 0 {
		t.Fatalf("capture: %d %s", code, out)
	}
	if out, code := r.run(t, []string{"C4_STORE=" + filepath.Join(r.dir, "store")}, "cp", "tree/", "src.c4m:"); code != 0 {
		t.Fatalf("capture: %d %s", code, out)
	}
	return &modeRun{baseRun: r, c4m: filepath.Join(r.dir, "x.c4m")}
}

// edits are the verbs that rewrite x.c4m, each one change.
var modeEdits = []struct {
	name string
	args []string
}{
	{"mv", []string{"mv", "x.c4m:a.txt", "x.c4m:sub/"}},
	{"rm", []string{"rm", "x.c4m:a.txt"}},
	{"mkdir", []string{"mkdir", "x.c4m:new/"}},
	{"cp into a c4m", []string{"cp", "src.c4m:other/c.txt", "x.c4m:sub/"}},
	{"cp a folder into a c4m", []string{"cp", "tree/other/", "x.c4m:copied/"}},
}

func modeOf(t *testing.T, p string) os.FileMode {
	t.Helper()
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestAnEditedC4mKeepsItsMode(t *testing.T) {
	for _, e := range modeEdits {
		for _, mode := range []os.FileMode{0o644, 0o640, 0o664, 0o600} {
			t.Run(fmt.Sprintf("%s %04o", e.name, mode), func(t *testing.T) {
				r := newModeRun(t)
				if err := os.Chmod(r.c4m, mode); err != nil {
					t.Fatal(err)
				}
				before, _ := os.ReadFile(r.c4m)
				out, code := r.run(t, []string{"C4_STORE=" + filepath.Join(r.dir, "store")}, e.args...)
				if code != 0 {
					t.Fatalf("exit %d: %s", code, out)
				}
				after, _ := os.ReadFile(r.c4m)
				if string(after) == string(before) {
					t.Fatalf("the edit didn't change the c4m")
				}
				if got := modeOf(t, r.c4m); got != mode {
					t.Errorf("mode after the edit is %04o, was %04o", got, mode)
				}
			})
		}
	}
}

func TestANewC4mGetsTheModeAShellGives(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
	}{
		{"cp of a file into a new c4m", []string{"cp", "src.c4m:other/c.txt", "new.c4m:"}},
		{"capture into a new c4m", []string{"cp", "tree/", "new.c4m:"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newModeRun(t)
			out, code := r.run(t, []string{"C4_STORE=" + filepath.Join(r.dir, "store")}, c.args...)
			if code != 0 {
				t.Fatalf("exit %d: %s", code, out)
			}
			if got := modeOf(t, filepath.Join(r.dir, "new.c4m")); got != defaultFileMode {
				t.Errorf("a new c4m is %04o, want %04o (0666 less the umask)", got, defaultFileMode)
			}
		})
	}
}

func TestAReadOnlyC4mIsRefused(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes a read-only file")
	}
	for _, e := range modeEdits {
		t.Run(e.name, func(t *testing.T) {
			r := newModeRun(t)
			if err := os.Chmod(r.c4m, 0o444); err != nil {
				t.Fatal(err)
			}
			before, _ := os.ReadFile(r.c4m)
			names := func() string {
				ents, _ := os.ReadDir(r.dir)
				var n []string
				for _, e := range ents {
					n = append(n, e.Name())
				}
				return strings.Join(n, " ")
			}
			listing := names()
			out, code := r.run(t, []string{"C4_STORE=" + filepath.Join(r.dir, "store")}, e.args...)
			if code != 1 {
				t.Fatalf("exit %d, want 1: %s", code, out)
			}
			if !strings.Contains(out, "x.c4m") || !strings.Contains(out, "left as it was") {
				t.Errorf("stderr doesn't name the c4m and say it was left: %s", out)
			}
			if after, _ := os.ReadFile(r.c4m); string(after) != string(before) {
				t.Errorf("the read-only c4m changed")
			}
			if got := modeOf(t, r.c4m); got != 0o444 {
				t.Errorf("mode is %04o, was 0444", got)
			}
			if now := names(); now != listing {
				t.Errorf("the folder changed: %q, was %q", now, listing)
			}
		})
	}
}
