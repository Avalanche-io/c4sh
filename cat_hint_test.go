package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

// cat refuses a c4m file as cat refuses a folder, and names the way to
// print the c4m file's text, for X.c4m and for a name whose NAME.c4m exists.
func TestRunCat_C4mRefusalNamesTheWayOut(t *testing.T) {
	te := newTestEnv(t)
	t.Setenv("C4_CONTEXT", "")
	noExt := strings.TrimSuffix(te.c4mPath, ".c4m")
	cases := map[string]struct{ arg, want string }{
		"X.c4m":            {te.c4mPath, "command cat " + te.c4mPath + "\n"},
		"NAME of NAME.c4m": {noExt, "command cat " + noExt + ".c4m\n"},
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
			if !strings.Contains(string(msg), "is a c4m file, not a content file; to print its text: "+c.want) {
				t.Errorf("message %q does not name %q", msg, strings.TrimSpace(c.want))
			}
		})
	}
}
