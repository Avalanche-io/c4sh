package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Avalanche-io/c4/c4m"
	"github.com/Avalanche-io/c4/scan"
	c4store "github.com/Avalanche-io/c4/store"
)

// `c4sh cp X.c4m:FILE DEST` writes one file itself, not through core's
// reconcile, so it follows reconcile's rules itself:
//   - A null C4 ID is content the c4m doesn't know. Reconcile plans nothing
//     for such an entry (reconcile/plan.go: "cannot create without a C4
//     ID"): an existing file is left as it is, and none is created. Through
//     1.0.26 cp truncated an existing file to 0 bytes, or created an empty
//     one, rc 0, silently. Now it does as reconcile does, rc 0, and says so
//     on stderr, naming the path.
//   - The bytes are written beside the destination, checked against the
//     entry's C4 ID, synced and renamed over it. A store that returns
//     wrong or short bytes leaves the destination as it was and names the
//     object. Through 1.0.26 cp truncated the destination first and wrote
//     whatever the store returned.

// nullExtractRun is a run with a store, a source folder scanned into two
// c4m files (with C4 IDs, and as a metadata scan, whose file IDs are null),
// and a full store.
type nullExtractRun struct {
	*baseRun
	store, withIDs, nullIDs string
	at                      time.Time
}

func newNullExtractRun(t *testing.T) *nullExtractRun {
	t.Helper()
	r := &nullExtractRun{baseRun: newBaseRun(t), at: time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)}
	src := filepath.Join(r.dir, "src")
	os.MkdirAll(src, 0o755)
	for name, body := range map[string]string{"top.txt": "top\n", "run.sh": "#!/bin/sh\necho hi\n"} {
		p := filepath.Join(src, name)
		os.WriteFile(p, []byte(body), 0o644)
		os.Chtimes(p, r.at, r.at)
	}
	os.Chmod(filepath.Join(src, "run.sh"), 0o755)
	r.store = filepath.Join(r.dir, "store")
	s, err := c4store.NewTreeStore(r.store)
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"top\n", "#!/bin/sh\necho hi\n"} {
		if _, err := s.Put(strings.NewReader(body)); err != nil {
			t.Fatal(err)
		}
	}
	r.withIDs = filepath.Join(r.dir, "ids.c4m")
	os.WriteFile(r.withIDs, []byte(baseScanText(t, src)), 0o644)
	m, err := scan.NewGeneratorWithOptions(scan.WithC4IDs(false)).GenerateFromPath(src)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c4m.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), " 4 top.txt -") && !strings.HasSuffix(strings.TrimSpace(lineOf(string(b), "top.txt")), "top.txt") {
		t.Fatalf("the metadata scan gives top.txt a C4 ID:\n%s", b)
	}
	r.nullIDs = filepath.Join(r.dir, "nullid.c4m")
	os.WriteFile(r.nullIDs, b, 0o644)
	return r
}

func lineOf(text, name string) string {
	for _, l := range strings.Split(text, "\n") {
		if strings.Contains(l, " "+name) {
			return l
		}
	}
	return ""
}

func (r *nullExtractRun) cp(t *testing.T, c4mPath, name, dest string) (string, int) {
	t.Helper()
	return r.run(t, []string{"C4_STORE=" + r.store}, "cp", c4mPath+":"+name, dest)
}

// storeObject is the path of id's object in the store.
func storeObject(t *testing.T, store, id string) string {
	t.Helper()
	var found string
	filepath.Walk(store, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && filepath.Base(p) == id {
			found = p
		}
		return nil
	})
	if found == "" {
		t.Fatalf("no object %s in %s", id, store)
	}
	return found
}

// besideFiles lists what is in dir apart from want.
func besideFiles(t *testing.T, dir string, want ...string) []string {
	t.Helper()
	ents, _ := os.ReadDir(dir)
	var extra []string
	for _, e := range ents {
		keep := false
		for _, w := range want {
			keep = keep || e.Name() == w
		}
		if !keep {
			extra = append(extra, e.Name())
		}
	}
	return extra
}

func TestCpOfOneFileWithANullIDLeavesAnExistingFile(t *testing.T) {
	r := newNullExtractRun(t)
	out := filepath.Join(r.dir, "out")
	os.MkdirAll(out, 0o755)
	dest := filepath.Join(out, "top.txt")
	before := []byte("twenty-six bytes of mine\n\n")
	os.WriteFile(dest, before, 0o600)
	old := time.Date(2020, 5, 6, 7, 8, 9, 0, time.UTC)
	os.Chtimes(dest, old, old)
	stderr, code := r.cp(t, r.nullIDs, "top.txt", dest)
	if code != 0 {
		t.Errorf("exit %d, want 0 as core's reconcile:\n%s", code, stderr)
	}
	if now, _ := os.ReadFile(dest); !bytes.Equal(now, before) {
		t.Errorf("the file changed: %q, was %q", now, before)
	}
	info, _ := os.Stat(dest)
	if info.Mode().Perm() != 0o600 || !info.ModTime().Equal(old) {
		t.Errorf("the file's mode or time changed: %v %v", info.Mode().Perm(), info.ModTime())
	}
	if !strings.Contains(stderr, dest) || !strings.Contains(stderr, "unknown") {
		t.Errorf("stderr does not name the path and say its content is unknown:\n%s", stderr)
	}
	if extra := besideFiles(t, out, "top.txt"); len(extra) != 0 {
		t.Errorf("left beside it: %v", extra)
	}
}

func TestCpOfOneFileWithANullIDCreatesNothing(t *testing.T) {
	r := newNullExtractRun(t)
	out := filepath.Join(r.dir, "out")
	os.MkdirAll(out, 0o755)
	dest := filepath.Join(out, "top.txt")
	stderr, code := r.cp(t, r.nullIDs, "top.txt", dest)
	if code != 0 {
		t.Errorf("exit %d, want 0 as core's reconcile:\n%s", code, stderr)
	}
	if _, err := os.Lstat(dest); err == nil {
		t.Errorf("a file was created for content the c4m doesn't know")
	}
	if !strings.Contains(stderr, dest) || !strings.Contains(stderr, "unknown") {
		t.Errorf("stderr does not name the path and say its content is unknown:\n%s", stderr)
	}
	if extra := besideFiles(t, out); len(extra) != 0 {
		t.Errorf("left in the folder: %v", extra)
	}
}

// A store whose object holds other bytes, or fewer, leaves the destination
// as it was, names the object, and fails.
func TestCpOfOneFileRefusesBytesThatAreNotItsID(t *testing.T) {
	for _, tc := range []struct {
		name   string
		damage func(body []byte) []byte
	}{
		{"other bytes of the same length", func(b []byte) []byte { return []byte("TOP\n") }},
		{"a short read", func(b []byte) []byte { return b[:2] }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newNullExtractRun(t)
			m, err := c4m.NewDecoder(bytes.NewReader(mustRead(t, r.withIDs))).Decode()
			if err != nil {
				t.Fatal(err)
			}
			id := findEntry(m, "top.txt").C4ID.String()
			obj := storeObject(t, r.store, id)
			os.Chmod(obj, 0o644)
			if err := os.WriteFile(obj, tc.damage(mustRead(t, obj)), 0o644); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(r.dir, "out")
			os.MkdirAll(out, 0o755)
			dest := filepath.Join(out, "top.txt")
			before := []byte("mine, not to be lost\n")
			os.WriteFile(dest, before, 0o644)
			stderr, code := r.cp(t, r.withIDs, "top.txt", dest)
			if code == 0 {
				t.Errorf("exit 0 with bytes that are not %s", id)
			}
			if now, _ := os.ReadFile(dest); !bytes.Equal(now, before) {
				t.Errorf("the file changed: %q, was %q", now, before)
			}
			if !strings.Contains(stderr, id) {
				t.Errorf("stderr does not name the object %s:\n%s", id, stderr)
			}
			if extra := besideFiles(t, out, "top.txt"); len(extra) != 0 {
				t.Errorf("left beside it: %v", extra)
			}
		})
	}
}

// The control: an ordinary extract writes the bytes, mode and time the
// c4m states, into a new path and over an existing file.
func TestCpOfOneFileWritesItsBytesModeAndTime(t *testing.T) {
	r := newNullExtractRun(t)
	out := filepath.Join(r.dir, "out")
	os.MkdirAll(out, 0o755)
	over := filepath.Join(out, "run.sh")
	os.WriteFile(over, []byte("something else\n"), 0o600)
	for _, tc := range []struct{ name, dest string }{
		{"into a new path", filepath.Join(out, "fresh.sh")},
		{"over an existing file", over},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stderr, code := r.cp(t, r.withIDs, "run.sh", tc.dest)
			if code != 0 {
				t.Fatalf("exit %d\n%s", code, stderr)
			}
			if got := string(mustRead(t, tc.dest)); got != "#!/bin/sh\necho hi\n" {
				t.Errorf("bytes %q", got)
			}
			info, _ := os.Stat(tc.dest)
			if info.Mode().Perm() != 0o755 || !info.ModTime().Equal(r.at) {
				t.Errorf("mode %v time %v, want 0755 %v", info.Mode().Perm(), info.ModTime(), r.at)
			}
		})
	}
	if extra := besideFiles(t, out, "run.sh", "fresh.sh"); len(extra) != 0 {
		t.Errorf("left in the folder: %v", extra)
	}
}

// A null mode never overwrites: written over an existing file, the file
// keeps its own mode, as it did when cp wrote into it in place. The entry
// is the scan's, with its mode made null through the package's API.
func TestCpOfOneFileWithANullModeKeepsTheExistingMode(t *testing.T) {
	r := newNullExtractRun(t)
	m, err := c4m.NewDecoder(bytes.NewReader(mustRead(t, r.withIDs))).Decode()
	if err != nil {
		t.Fatal(err)
	}
	findEntry(m, "top.txt").Mode = 0
	b, err := c4m.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(lineOf(string(b), "top.txt"), "- ") {
		t.Fatalf("top.txt's mode is not null:\n%s", b)
	}
	nullMode := filepath.Join(r.dir, "nullmode.c4m")
	os.WriteFile(nullMode, b, 0o644)
	dest := filepath.Join(r.dir, "top.txt")
	os.WriteFile(dest, []byte("old\n"), 0o640)
	os.Chmod(dest, 0o640)
	stderr, code := r.cp(t, nullMode, "top.txt", dest)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	info, _ := os.Stat(dest)
	if got := string(mustRead(t, dest)); got != "top\n" || info.Mode().Perm() != 0o640 {
		t.Errorf("bytes %q mode %v, want %q 0640", got, info.Mode().Perm(), "top\n")
	}
}

// A null mode on a file that doesn't exist yet takes the platform default,
// as the maintainer ruled (2026-11-03): what a plain os.Create gives under
// this process's umask, which the c4sh it runs inherits. The entry is the
// scan's, with its mode made null through the package's API.
func TestCpOfOneFileWithANullModeCreatesWithThePlatformDefault(t *testing.T) {
	r := newNullExtractRun(t)
	probe := filepath.Join(r.dir, "default-mode-probe")
	f, err := os.Create(probe)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	pinfo, _ := os.Stat(probe)
	want := pinfo.Mode().Perm()
	if want == 0o600 {
		t.Skip("under this umask the platform default is 0600, the writer's temp-file mode: nothing to tell apart")
	}
	m, err := c4m.NewDecoder(bytes.NewReader(mustRead(t, r.withIDs))).Decode()
	if err != nil {
		t.Fatal(err)
	}
	findEntry(m, "top.txt").Mode = 0
	b, err := c4m.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(lineOf(string(b), "top.txt"), "- ") {
		t.Fatalf("top.txt's mode is not null:\n%s", b)
	}
	nullMode := filepath.Join(r.dir, "nullmode-create.c4m")
	os.WriteFile(nullMode, b, 0o644)
	dest := filepath.Join(r.dir, "created", "top.txt")
	stderr, code := r.cp(t, nullMode, "top.txt", dest)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(mustRead(t, dest)); got != "top\n" || info.Mode().Perm() != want {
		t.Errorf("bytes %q mode %v, want %q and the platform default %v", got, info.Mode().Perm(), "top\n", want)
	}
}
