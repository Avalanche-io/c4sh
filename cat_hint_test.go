package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cat refuses a c4m file as cat refuses a folder, and says that `command
// cat` prints its text, for X.c4m and for a name whose NAME.c4m exists. The
// hint never builds a command from the name: a name holding a space, a
// quote or $( would make a pasted line fail or run something.
func TestRunCat_C4mRefusalNamesTheWayOut(t *testing.T) {
	te := newTestEnv(t)
	t.Setenv("C4_CONTEXT", "")
	noExt := strings.TrimSuffix(te.c4mPath, ".c4m")

	odd := filepath.Join(t.TempDir(), "my shots'$(touch pwned)")
	data, err := os.ReadFile(te.c4mPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(odd+".c4m", data, 0o644); err != nil {
		t.Fatal(err)
	}

	const hint = "is a c4m file, not a content file; `command cat` prints its text\n"
	cases := map[string]struct{ arg, want string }{
		"X.c4m":                {te.c4mPath, te.c4mPath + ": " + hint},
		"NAME of NAME.c4m":     {noExt, noExt + ": " + noExt + ".c4m " + hint},
		"odd X.c4m":            {odd + ".c4m", odd + ".c4m: " + hint},
		"odd NAME of NAME.c4m": {odd, odd + ": " + odd + ".c4m " + hint},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			withTestExit(t)
			r, w, _ := os.Pipe()
			orig := os.Stderr
			os.Stderr = w
			code := catchExit(func() { runCat([]string{c.arg}) })
			w.Close()
			os.Stderr = orig
			msg, _ := io.ReadAll(r)

			if code != 1 {
				t.Errorf("exit %d, want 1", code)
			}
			if string(msg) != "c4sh: cat: "+c.want {
				t.Errorf("message %q, want %q", msg, "c4sh: cat: "+c.want)
			}
			if strings.Contains(string(msg), "command cat "+filepath.Dir(c.arg)) || strings.Contains(string(msg), "command cat "+c.arg) {
				t.Errorf("message %q builds a command from the name", msg)
			}
		})
	}
}
