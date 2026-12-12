package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Avalanche-io/c4/c4m"
)

// A destination c4m that exists but does not decode is refused by cp,
// naming the file and the decode error, before anything is written. Only
// a destination that does not exist is created. Through 1.0.26 cp dropped
// every load error but a missing file's alike, and wrote over the
// destination a c4m holding only what was copied in: rc 0, nothing said,
// everything the destination described gone.
//
// Each destination is a scan of a real folder {k1.txt, k2.txt, k3.txt}
// with one line (k2.txt's) broken in one field.

// destLoadFolder writes files under dir, every file and the folder dated
// 2026-01-02T03:04:00Z, and returns a scan of it.
func destLoadFolder(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	at := time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		os.Chtimes(p, at, at)
	}
	os.Chtimes(dir, at, at)
	return baseScanText(t, dir)
}

// brokenField is one field of k2.txt's line made invalid, and the words the
// decoder's error uses for it.
type brokenField struct {
	name   string
	mangle func(line string) string
	says   string
}

var brokenFields = []brokenField{
	{"size", func(l string) string { return strings.Replace(l, " 3 k2.txt", " 3x k2.txt", 1) }, `invalid size "3x"`},
	{"C4 ID", func(l string) string { return l[:len(l)-5] }, "invalid C4 ID"},
	{"timestamp", func(l string) string {
		return strings.Replace(l, "2026-01-02T03:04:00Z", "2026-13-02T03:04:00Z", 1)
	}, "invalid timestamp"},
	{"mode", func(l string) string { return strings.Replace(l, "-rw-r--r--", "-rw-r?-r--", 1) }, "invalid mode"},
}

// breakLine returns text with k2.txt's line changed by f, and that line's number.
func breakLine(t *testing.T, text string, f brokenField) (string, int) {
	t.Helper()
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if !strings.Contains(l, " k2.txt ") {
			continue
		}
		broken := f.mangle(l)
		if broken == l {
			t.Fatalf("breaking the %s left the line as it was: %q", f.name, l)
		}
		lines[i] = broken
		return strings.Join(lines, "\n"), i + 1
	}
	t.Fatalf("no k2.txt line in:\n%s", text)
	return "", 0
}

func TestCpRefusesADestinationC4mThatDoesNotDecode(t *testing.T) {
	r := newBaseRun(t)
	store := filepath.Join(r.dir, "store")
	os.MkdirAll(store, 0o755)
	env := []string{"C4_STORE=" + store}
	good := destLoadFolder(t, filepath.Join(r.dir, "dest-tree"), map[string]string{"k1.txt": "k1\n", "k2.txt": "k2\n", "k3.txt": "k3\n"})
	src := destLoadFolder(t, filepath.Join(r.dir, "src-tree"), map[string]string{"x.txt": "x\n"})
	os.WriteFile(filepath.Join(r.dir, "X.c4m"), []byte(src), 0o644)
	os.WriteFile(filepath.Join(r.dir, "new.txt"), []byte("new\n"), 0o644)
	forms := []struct {
		name string
		args func(dest string) []string
	}{
		{"cp X.c4m: DEST.c4m:", func(dest string) []string { return []string{"cp", "X.c4m:", dest + ":"} }},
		{"cp new.txt DEST.c4m:", func(dest string) []string { return []string{"cp", "new.txt", dest + ":"} }},
	}
	for _, f := range brokenFields {
		bad, line := breakLine(t, good, f)
		if _, err := c4m.NewDecoder(strings.NewReader(bad)).Decode(); err == nil {
			t.Fatalf("the decoder accepts the c4m with a broken %s", f.name)
		}
		for _, form := range forms {
			t.Run(form.name+", broken "+f.name, func(t *testing.T) {
				dest := "bad-" + strings.ReplaceAll(f.name, " ", "") + "-" + strings.Fields(form.name)[1] + ".c4m"
				dest = strings.ReplaceAll(dest, ":", "")
				p := filepath.Join(r.dir, dest)
				os.WriteFile(p, []byte(bad), 0o644)
				stderr, code := r.run(t, env, form.args(dest)...)
				if code == 0 {
					t.Errorf("c4sh %v: exit 0", form.args(dest))
				}
				if now, _ := os.ReadFile(p); !bytes.Equal(now, []byte(bad)) {
					t.Errorf("the destination c4m changed:\nbefore:\n%s\nafter:\n%s", bad, now)
				}
				for _, want := range []string{dest, "line " + strconv.Itoa(line), f.says} {
					if !strings.Contains(stderr, want) {
						t.Errorf("the refusal does not say %q:\n%s", want, stderr)
					}
				}
			})
		}
	}
	// A good c4m cut short by its last 40 bytes, as `head -c -40` (GNU)
	// leaves it: the decoder's own error is what the refusal carries.
	short := good[:len(good)-40]
	_, shortErr := c4m.NewDecoder(strings.NewReader(short)).Decode()
	if shortErr == nil {
		t.Fatal("the decoder accepts the c4m cut short by 40 bytes")
	}
	for _, form := range forms {
		t.Run(form.name+", cut short by 40 bytes", func(t *testing.T) {
			dest := strings.ReplaceAll("short-"+strings.Fields(form.name)[1]+".c4m", ":", "")
			p := filepath.Join(r.dir, dest)
			os.WriteFile(p, []byte(short), 0o644)
			stderr, code := r.run(t, env, form.args(dest)...)
			if code == 0 {
				t.Errorf("c4sh %v: exit 0", form.args(dest))
			}
			if now, _ := os.ReadFile(p); !bytes.Equal(now, []byte(short)) {
				t.Errorf("the destination c4m changed:\nbefore:\n%s\nafter:\n%s", short, now)
			}
			for _, want := range []string{dest, shortErr.Error()} {
				if !strings.Contains(stderr, want) {
					t.Errorf("the refusal does not say %q:\n%s", want, stderr)
				}
			}
		})
	}
	// Controls: a destination that does not exist is created; a good one is
	// merged into.
	for _, form := range forms {
		t.Run(form.name+", no destination yet", func(t *testing.T) {
			dest := "new-" + strings.Fields(form.name)[1] + ".c4m"
			dest = strings.ReplaceAll(dest, ":", "")
			stderr, code := r.run(t, env, form.args(dest)...)
			if code != 0 {
				t.Fatalf("exit %d\n%s", code, stderr)
			}
			m, err := c4m.NewDecoder(bytes.NewReader(mustRead(t, filepath.Join(r.dir, dest)))).Decode()
			if err != nil || len(m.Entries) != 1 {
				t.Errorf("the new destination does not hold one entry: %v", err)
			}
		})
		t.Run(form.name+", a destination that decodes", func(t *testing.T) {
			dest := "good-" + strings.Fields(form.name)[1] + ".c4m"
			dest = strings.ReplaceAll(dest, ":", "")
			os.WriteFile(filepath.Join(r.dir, dest), []byte(good), 0o644)
			stderr, code := r.run(t, env, form.args(dest)...)
			if code != 0 {
				t.Fatalf("exit %d\n%s", code, stderr)
			}
			m, err := c4m.NewDecoder(bytes.NewReader(mustRead(t, filepath.Join(r.dir, dest)))).Decode()
			if err != nil || len(m.Entries) != 4 {
				t.Errorf("the destination does not hold its three entries and the new one: %v", err)
			}
		})
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
