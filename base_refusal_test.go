package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A c4m whose first line names a base (the C4 ID of an earlier
// description) holds only the changes after it. c4sh does not read the
// base, so every verb that reads a c4m as a tree refuses one, naming the
// base, and changes nothing. Through 1.0.26 each took the changes for the
// whole tree: `cp d1.c4m: DIR` removed the files only the base holds, rc 0,
// and with an empty store their bytes were in no file and no store.
//
// The inputs are made by core's own CLI, as a person makes them: three
// trees stored with `c4 id -s`, and `c4 diff` between them (d1.c4m, one
// change section over the base t0; chain2.c4m, two).

// baseTools builds c4sh from this package and core's c4 from the module
// c4sh pins.
func baseTools(t *testing.T) (c4sh, c4 string) {
	t.Helper()
	if testing.Short() {
		t.Skip("builds c4sh and core's c4")
	}
	dir := t.TempDir()
	c4sh = filepath.Join(dir, "c4sh")
	c4 = filepath.Join(dir, "c4")
	for _, b := range [][]string{{c4sh, "."}, {c4, "github.com/Avalanche-io/c4/cmd/c4"}} {
		out, err := exec.Command("go", "build", "-o", b[0], b[1]).CombinedOutput()
		if err != nil {
			t.Fatalf("go build %s: %v\n%s", b[1], err, out)
		}
	}
	return c4sh, c4
}

type baseRun struct {
	dir, c4sh, c4, base string
	env                 []string
}

// run runs bin in r.dir with r.env plus extra, and returns its output and
// exit code.
func (r *baseRun) run(t *testing.T, extra []string, bin string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = r.dir
	cmd.Env = append(append([]string{}, r.env...), extra...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("%s %v: %v", bin, args, err)
	}
	return out.String(), errb.String(), code
}

// newBaseRun makes t0 {in.txt}, t1 {in.txt, a.txt} and t2 {in.txt, a.txt,
// b.txt}, stores each with `c4 id -s` in store/, and writes d1.c4m (`c4
// diff t0 t1`) and chain2.c4m (that, then `c4 diff t1 t2`).
func newBaseRun(t *testing.T) *baseRun {
	t.Helper()
	c4sh, c4 := baseTools(t)
	dir := t.TempDir()
	r := &baseRun{dir: dir, c4sh: c4sh, c4: c4, env: []string{
		"HOME=" + filepath.Join(dir, "home"), "USERPROFILE=" + filepath.Join(dir, "home"),
		"PATH=" + os.Getenv("PATH"), "TZ=UTC", "C4_CONTEXT=", "C4_CWD=", "C4_REMOTE_STORE=",
		"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "TEMP=" + os.Getenv("TEMP"), "TMP=" + os.Getenv("TMP"),
	}}
	os.MkdirAll(filepath.Join(dir, "home"), 0o755)
	os.MkdirAll(filepath.Join(dir, "store"), 0o755)
	files := map[string]map[string]string{
		"t0": {"in.txt": "in\n"},
		"t1": {"in.txt": "in\n", "a.txt": "a\n"},
		"t2": {"in.txt": "in\n", "a.txt": "a\n", "b.txt": "b\n"},
	}
	at := time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)
	for tree, fs := range files {
		for name, body := range fs {
			p := filepath.Join(dir, tree, name)
			os.MkdirAll(filepath.Dir(p), 0o755)
			os.WriteFile(p, []byte(body), 0o644)
			os.Chtimes(p, at, at)
		}
		os.Chtimes(filepath.Join(dir, tree), at, at)
	}
	full := []string{"C4_STORE=" + filepath.Join(dir, "store")}
	for _, tree := range []string{"t0", "t1", "t2"} {
		if _, e, code := r.run(t, full, c4, "id", "-s", tree); code != 0 {
			t.Fatalf("c4 id -s %s: %d %s", tree, code, e)
		}
	}
	d1, _, _ := r.run(t, full, c4, "diff", "t0", "t1")
	d2, _, _ := r.run(t, full, c4, "diff", "t1", "t2")
	os.WriteFile(filepath.Join(dir, "d1.c4m"), []byte(d1), 0o644)
	os.WriteFile(filepath.Join(dir, "chain2.c4m"), []byte(d1+d2), 0o644)
	r.base = strings.SplitN(d1, "\n", 2)[0]
	if len(r.base) != 90 || !strings.HasPrefix(r.base, "c4") {
		t.Fatalf("d1.c4m does not start with a base: %q", r.base)
	}
	return r
}

// scanOf is core's scan of a folder, every file and time in it.
func (r *baseRun) scanOf(t *testing.T, folder string) string {
	t.Helper()
	out, e, code := r.run(t, []string{"C4_STORE=" + filepath.Join(r.dir, "store")}, r.c4, "id", folder)
	if code != 0 {
		t.Fatalf("c4 id %s: %d %s", folder, code, e)
	}
	return out
}

// copyTree copies src to dst, file times kept.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		q := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(q, 0o755)
		}
		b, _ := os.ReadFile(p)
		os.WriteFile(q, b, 0o644)
		return os.Chtimes(q, info.ModTime(), info.ModTime())
	})
	info, _ := os.Stat(src)
	os.Chtimes(dst, info.ModTime(), info.ModTime())
}

func TestCpRefusesAC4mThatNamesABase(t *testing.T) {
	r := newBaseRun(t)
	for _, in := range []string{"d1.c4m", "chain2.c4m"} {
		for _, st := range []string{"full", "empty"} {
			t.Run(in+", "+st+" store", func(t *testing.T) {
				store := filepath.Join(r.dir, "store")
				if st == "empty" {
					store = t.TempDir()
				}
				dest := "dest-" + strings.TrimSuffix(in, ".c4m") + "-" + st
				copyTree(t, filepath.Join(r.dir, "t2"), filepath.Join(r.dir, dest))
				before := r.scanOf(t, dest)
				_, stderr, code := r.run(t, []string{"C4_STORE=" + store}, r.c4sh, "cp", in+":", dest+"/")
				if code == 0 {
					t.Errorf("c4sh cp %s: %s/: exit 0", in, dest)
				}
				if !strings.Contains(stderr, r.base) {
					t.Errorf("the refusal does not name the base %s:\n%s", r.base, stderr)
				}
				if after := r.scanOf(t, dest); after != before {
					t.Errorf("the folder changed:\nbefore:\n%s\nafter:\n%s", before, after)
				}
			})
		}
	}
}

// Every verb that reads a c4m as a tree refuses one naming a base, names
// the base, and leaves the c4m byte for byte as it was. The verbs that
// rewrite a c4m used to save it without its base line.
func TestEveryTreeVerbRefusesABase(t *testing.T) {
	r := newBaseRun(t)
	os.WriteFile(filepath.Join(r.dir, "new.txt"), []byte("new\n"), 0o644)
	for _, in := range []string{"d1.c4m", "chain2.c4m"} {
		for _, v := range []struct {
			name string
			args []string
			env  []string
		}{
			{"ls", []string{"ls", "IN:"}, nil},
			{"cat", []string{"cat", "IN:a.txt"}, nil},
			{"cp to a folder", []string{"cp", "IN:", "out-dir/"}, nil},
			{"cp to another c4m", []string{"cp", "IN:", "out.c4m:"}, nil},
			{"cp a file into it", []string{"cp", "new.txt", "IN:"}, nil},
			{"cp from another c4m into it", []string{"cp", "t2.c4m:b.txt", "IN:copied/"}, nil},
			{"mv", []string{"mv", "IN:a.txt", "IN:z.txt"}, nil},
			{"rm", []string{"rm", "IN:a.txt"}, nil},
			{"mkdir", []string{"mkdir", "IN:newdir"}, nil},
			{"pool", []string{"pool", "IN", "pool-out"}, nil},
			{"rsync push", []string{"rsync", "IN", "remote:deliveries/"}, nil},
			{"ls inside its context", []string{"ls"}, []string{"C4_CONTEXT=IN"}},
		} {
			t.Run(in+", "+v.name, func(t *testing.T) {
				c := filepath.Join(r.dir, "v-"+strings.ReplaceAll(v.name, " ", "-")+"-"+in)
				orig, _ := os.ReadFile(filepath.Join(r.dir, in))
				os.WriteFile(c, orig, 0o644)
				rel := filepath.Base(c)
				args := make([]string, len(v.args))
				for i, a := range v.args {
					args[i] = strings.Replace(a, "IN", rel, 1)
				}
				env := []string{"C4_STORE=" + filepath.Join(r.dir, "store")}
				for _, e := range v.env {
					env = append(env, strings.Replace(e, "IN", c, 1))
				}
				if v.name == "cp from another c4m into it" {
					r.run(t, env, r.c4, "id", "t2")
					out, _, _ := r.run(t, env, r.c4, "id", "t2")
					os.WriteFile(filepath.Join(r.dir, "t2.c4m"), []byte(out), 0o644)
				}
				_, stderr, code := r.run(t, env, r.c4sh, args...)
				if code == 0 {
					t.Errorf("c4sh %v: exit 0", args)
				}
				if !strings.Contains(stderr, r.base) {
					t.Errorf("c4sh %v does not name the base %s:\n%s", args, r.base, stderr)
				}
				if now, _ := os.ReadFile(c); !bytes.Equal(now, orig) {
					t.Errorf("c4sh %v changed the c4m:\nbefore:\n%s\nafter:\n%s", args, orig, now)
				}
			})
		}
	}
}
