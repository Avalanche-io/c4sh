package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	c4store "github.com/Avalanche-io/c4/store"
)

// cp of an empty folder to a c4m and to folders makes each folder, as
// cp -R does. Through 1.0.28 it made none and exited 0.

func emptySourceSetup(t *testing.T) (dir, src string) {
	t.Helper()
	dir = t.TempDir()
	storePath := filepath.Join(dir, "store")
	c4store.NewTreeStore(storePath)
	t.Setenv("C4_STORE", storePath)
	t.Setenv("C4_CONTEXT", "")
	src = filepath.Join(dir, "EMPTY")
	if err := os.Mkdir(src, 0755); err != nil {
		t.Fatal(err)
	}
	return dir, src
}

func TestCpEmptyFolderMakesEachDestinationFolder(t *testing.T) {
	for _, tc := range []struct{ name, src, dst, made string }{
		{"new/", "EMPTY/", "new/", "new"},
		{"new, no slash", "EMPTY/", "new", "new"},
		{"the source without a slash", "EMPTY", "new", "new"},
		{"under a missing parent", "EMPTY/", "missing/parent/new/", "missing/parent/new"},
		{"into a folder that exists, under its own name", "EMPTY", "have", "have/EMPTY"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, _ := emptySourceSetup(t)
			if err := os.Mkdir(filepath.Join(dir, "have"), 0755); err != nil {
				t.Fatal(err)
			}
			// Joined by hand: filepath.Join would clean the slashes away.
			code, out := runCpCapturing(t, dir+"/"+tc.src, filepath.Join(dir, "x.c4m")+":", dir+"/"+tc.dst, dir+"/second/")
			if code > 0 {
				t.Fatalf("exit %d: %s", code, out)
			}
			for _, d := range []string{tc.made, "second"} {
				fi, err := os.Stat(filepath.Join(dir, filepath.FromSlash(d)))
				if err != nil || !fi.IsDir() {
					t.Errorf("%s was not made: %v", d, err)
				}
			}
		})
	}
}

// A destination folder that can't be made is a failure, named once, for an
// empty source and a filled one alike. Through 1.0.28 the empty one exited
// 0, and the filled one repeated the line for every file and folder.
func TestCpNamesADestinationThatCannotBeMadeOnce(t *testing.T) {
	for _, filled := range []bool{false, true} {
		dir, src := emptySourceSetup(t)
		if filled {
			for _, f := range []string{"a", "b", "c"} {
				if err := os.WriteFile(filepath.Join(src, f), []byte(f), 0644); err != nil {
					t.Fatal(err)
				}
			}
		}
		file := filepath.Join(dir, "file")
		if err := os.WriteFile(file, []byte("kept"), 0644); err != nil {
			t.Fatal(err)
		}
		code, out := runCpCapturing(t, src+"/", filepath.Join(dir, "x.c4m")+":", file)
		if code != 1 || strings.Count(out, "\n") != 1 || !strings.Contains(out, file) {
			t.Errorf("filled %v: exit %d, want 1 and one line naming %s:\n%s", filled, code, file, out)
		}
		if b, _ := os.ReadFile(file); string(b) != "kept" {
			t.Errorf("the file in the way now holds %q", b)
		}
	}
}
