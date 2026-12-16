package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Avalanche-io/c4/c4m"
	"github.com/Avalanche-io/c4/scan"
	c4store "github.com/Avalanche-io/c4/store"
)

// A c4m whose first line names a base (the C4 ID of an earlier
// description) holds only the changes after it. c4sh does not read the
// base, so every verb that reads a c4m as a tree refuses one, naming the
// base, and changes nothing. Released c4sh took a section naming two or
// more entries for the whole tree, and cp to a folder removed what only the
// base names; a one-entry section was copied as a single file until an
// unreleased change made it a folder like any other. The verbs that rewrite
// a c4m saved it without its base line.
//
// The inputs are testdata/base-vector/*.c4m, each the stdout of core's own
// `c4 diff` (make.sh there says which command and which c4 made each): a
// section naming one entry and one naming two, each as c4 1.0.26 writes it
// (ending with the new state's bare C4 ID) and as c4 1.0.27 writes it; the
// pretty form; and two sections.

// baseVectors are the checked-in inputs, by file name.
func baseVectors(t *testing.T) map[string][]byte {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("testdata", "base-vector", "*.c4m"))
	if err != nil || len(files) < 7 {
		t.Fatalf("base vectors: %v, %d files", err, len(files))
	}
	out := make(map[string][]byte, len(files))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(f)] = b
	}
	return out
}

// theBase is the C4 ID every vector names: t0's description ID.
func theBase(t *testing.T, vectors map[string][]byte) string {
	t.Helper()
	first := strings.TrimSpace(strings.SplitN(string(vectors["one-entry.c4m"]), "\n", 2)[0])
	if len(first) != 90 || !strings.HasPrefix(first, "c4") {
		t.Fatalf("one-entry.c4m does not start with a base: %q", first)
	}
	return first
}

// buildC4sh builds c4sh from this package.
func buildC4sh(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("builds c4sh")
	}
	bin := filepath.Join(t.TempDir(), "c4sh")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

type baseRun struct {
	dir, c4sh string
	env       []string
}

func newBaseRun(t *testing.T) *baseRun {
	t.Helper()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "home"), 0o755)
	return &baseRun{dir: dir, c4sh: buildC4sh(t), env: []string{
		"HOME=" + filepath.Join(dir, "home"), "USERPROFILE=" + filepath.Join(dir, "home"),
		"PATH=" + os.Getenv("PATH"), "TZ=UTC", "C4_CONTEXT=", "C4_CWD=", "C4_REMOTE_STORE=",
		"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "TEMP=" + os.Getenv("TEMP"), "TMP=" + os.Getenv("TMP"),
	}}
}

// run runs c4sh in r.dir and returns its stderr and exit code.
func (r *baseRun) run(t *testing.T, extra []string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(r.c4sh, args...)
	cmd.Dir = r.dir
	cmd.Env = append(append([]string{}, r.env...), extra...)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		return errb.String(), ee.ExitCode()
	} else if err != nil {
		t.Fatalf("c4sh %v: %v", args, err)
	}
	return errb.String(), 0
}

// theWholeTree is every file the vectors' trees hold.
var theWholeTree = map[string]string{"in.txt": "in\n", "a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"}

// writeWholeTree writes theWholeTree into dir, times settled as make.sh sets them.
func writeWholeTree(t *testing.T, dir string) {
	t.Helper()
	at := time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)
	os.MkdirAll(dir, 0o755)
	for name, body := range theWholeTree {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(body), 0o644)
		os.Chtimes(p, at, at)
	}
	folder := time.Date(2025, 1, 1, 1, 1, 0, 0, time.UTC)
	os.Chtimes(dir, folder, folder)
}

// scanText is a scan of dir, every file, size, time and C4 ID in it.
func baseScanText(t *testing.T, dir string) string {
	t.Helper()
	m, err := scan.NewGenerator().GenerateFromPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c4m.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// fullStore is a store at dir holding every content theWholeTree holds.
func fullStore(t *testing.T, dir string) {
	t.Helper()
	s, err := c4store.NewTreeStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range theWholeTree {
		if _, err := s.Put(strings.NewReader(body)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCpRefusesAC4mThatNamesABase(t *testing.T) {
	vectors := baseVectors(t)
	base := theBase(t, vectors)
	r := newBaseRun(t)
	full := filepath.Join(r.dir, "store-full")
	fullStore(t, full)
	for name, body := range vectors {
		for _, st := range []string{"full", "empty"} {
			t.Run(name+", "+st+" store", func(t *testing.T) {
				store := full
				if st == "empty" {
					store = t.TempDir()
				}
				in := "in-" + st + "-" + name
				os.WriteFile(filepath.Join(r.dir, in), body, 0o644)
				dest := "dest-" + st + "-" + strings.TrimSuffix(name, ".c4m")
				writeWholeTree(t, filepath.Join(r.dir, dest))
				before := baseScanText(t, filepath.Join(r.dir, dest))
				stderr, code := r.run(t, []string{"C4_STORE=" + store}, "cp", in+":", dest+"/")
				if code == 0 {
					t.Errorf("c4sh cp %s: %s/: exit 0", in, dest)
				}
				if !strings.Contains(stderr, base) {
					t.Errorf("the refusal does not name the base %s:\n%s", base, stderr)
				}
				if after := baseScanText(t, filepath.Join(r.dir, dest)); after != before {
					t.Errorf("the folder changed:\nbefore:\n%s\nafter:\n%s", before, after)
				}
			})
		}
	}
}

// Every verb that reads a c4m as a tree refuses one naming a base, names
// the base, and leaves the c4m byte for byte as it was.
func TestEveryTreeVerbRefusesABase(t *testing.T) {
	vectors := baseVectors(t)
	base := theBase(t, vectors)
	r := newBaseRun(t)
	store := filepath.Join(r.dir, "store")
	fullStore(t, store)
	os.WriteFile(filepath.Join(r.dir, "new.txt"), []byte("new\n"), 0o644)
	// A c4m with no base, to copy from.
	writeWholeTree(t, filepath.Join(r.dir, "whole"))
	os.WriteFile(filepath.Join(r.dir, "whole.c4m"), []byte(baseScanText(t, filepath.Join(r.dir, "whole"))), 0o644)
	verbs := []struct {
		name string
		args []string
		ctx  bool
	}{
		{"ls", []string{"ls", "IN:"}, false},
		{"cat", []string{"cat", "IN:a.txt"}, false},
		{"cp to a folder", []string{"cp", "IN:", "out-dir/"}, false},
		{"cp to another c4m", []string{"cp", "IN:", "out.c4m:"}, false},
		{"cp a file into it", []string{"cp", "new.txt", "IN:"}, false},
		{"cp from another c4m into it", []string{"cp", "whole.c4m:b.txt", "IN:copied/"}, false},
		{"cp a folder into it", []string{"cp", "whole/", "IN:"}, false},
		// Several destinations: it and a folder. Through 1.0.27 the c4m was
		// replaced by the folder's description, rc 0 (cp_multi_merge_test.go).
		{"cp a folder into it and a folder", []string{"cp", "whole/", "IN:", "IN-copy/"}, false},
		{"mv", []string{"mv", "IN:a.txt", "IN:z.txt"}, false},
		{"rm", []string{"rm", "IN:a.txt"}, false},
		{"mkdir", []string{"mkdir", "IN:newdir"}, false},
		{"pool", []string{"pool", "IN", "pool-out"}, false},
		{"rsync push", []string{"rsync", "IN", "remote:deliveries/"}, false},
		{"ls inside its context", []string{"ls"}, true},
	}
	for name, body := range vectors {
		for _, v := range verbs {
			t.Run(name+", "+v.name, func(t *testing.T) {
				in := "v-" + strings.ReplaceAll(v.name, " ", "-") + "-" + name
				p := filepath.Join(r.dir, in)
				os.WriteFile(p, body, 0o644)
				args := make([]string, len(v.args))
				for i, a := range v.args {
					args[i] = strings.Replace(a, "IN", in, 1)
				}
				env := []string{"C4_STORE=" + store}
				if v.ctx {
					env = append(env, "C4_CONTEXT="+p)
				}
				stderr, code := r.run(t, env, args...)
				if code == 0 {
					t.Errorf("c4sh %v: exit 0", args)
				}
				if !strings.Contains(stderr, base) {
					t.Errorf("c4sh %v does not name the base %s:\n%s", args, base, stderr)
				}
				if now, _ := os.ReadFile(p); !bytes.Equal(now, body) {
					t.Errorf("c4sh %v changed the c4m:\nbefore:\n%s\nafter:\n%s", args, body, now)
				}
			})
		}
	}
}
