package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Avalanche-io/c4/c4m"
	"github.com/Avalanche-io/c4/scan"
)

// cd reports its failure. Through 1.0.26 the shell's cd wrapper was
// eval "$(command c4sh cd "$@")": when c4sh cd failed it printed the
// error, exit 1, and the eval of its empty output returned 0, so `cd X ||
// …` went on, and a script under set -e kept running, in bash and in zsh.
// And c4sh cd entered a c4m it can't read: one that doesn't decode, or one
// naming a base (which every other verb refuses), exit 0. Now the wrapper
// returns c4sh's exit, and c4sh cd refuses both, entering nothing.

type cdFixture struct {
	dir, c4sh string
}

func newCdFixture(t *testing.T) cdFixture {
	t.Helper()
	f := cdFixture{dir: t.TempDir(), c4sh: buildC4sh(t)}
	tree := filepath.Join(f.dir, "tree")
	os.MkdirAll(filepath.Join(tree, "sub"), 0o755)
	os.WriteFile(filepath.Join(tree, "sub", "a"), []byte("a\n"), 0o644)
	m, err := scan.NewGenerator().GenerateFromPath(tree)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c4m.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(f.dir, "p.c4m"), b, 0o644)
	os.WriteFile(filepath.Join(f.dir, "bad.c4m"), []byte("this is not a c4m\n"), 0o644)
	based, err := os.ReadFile(filepath.Join("testdata", "base-vector", "two-entries.c4m"))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(f.dir, "based.c4m"), based, 0o644)
	return f
}

func (f cdFixture) env() []string {
	return []string{"HOME=" + f.dir, "USERPROFILE=" + f.dir, "TZ=UTC", "C4_CONTEXT=", "C4_CWD=",
		"PATH=" + filepath.Dir(f.c4sh) + string(os.PathListSeparator) + os.Getenv("PATH")}
}

// The binary: entering a c4m that doesn't decode, or that names a base, is
// refused, exit 1, nothing on stdout (so a wrapper evals nothing).
func TestCdRefusesAC4mItCannotRead(t *testing.T) {
	f := newCdFixture(t)
	for _, c := range []struct{ arg, want string }{
		{"bad.c4m", "bad.c4m"},
		{"based.c4m", "names a base"},
		{"bad.c4m:sub/", "bad.c4m"},
	} {
		t.Run(c.arg, func(t *testing.T) {
			cmd := exec.Command(f.c4sh, "cd", c.arg)
			cmd.Dir = f.dir
			cmd.Env = f.env()
			var stdout, stderr strings.Builder
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			ee, ok := err.(*exec.ExitError)
			if !ok || ee.ExitCode() != 1 {
				t.Fatalf("c4sh cd %s: %v, want exit 1; stdout %q stderr %q", c.arg, err, stdout.String(), stderr.String())
			}
			if stdout.String() != "" {
				t.Errorf("stdout %q: a refusal must give the wrapper nothing to eval", stdout.String())
			}
			if !strings.Contains(stderr.String(), c.want) {
				t.Errorf("stderr %q doesn't say %q", stderr.String(), c.want)
			}
		})
	}
	t.Run("an empty c4m is an empty tree and is entered", func(t *testing.T) {
		os.WriteFile(filepath.Join(f.dir, "empty.c4m"), nil, 0o644)
		cmd := exec.Command(f.c4sh, "cd", "empty.c4m")
		cmd.Dir = f.dir
		cmd.Env = f.env()
		out, err := cmd.Output()
		if err != nil || !strings.Contains(string(out), "C4_CONTEXT") {
			t.Fatalf("c4sh cd empty.c4m: %v %q", err, out)
		}
	})
}

// The wrapper, in bash and zsh, with and without set -u: each failed cd
// returns non-zero and leaves the context as it was; each good one returns
// 0 and moves.
func TestCdWrapperReturnsTheFailure(t *testing.T) {
	f := newCdFixture(t)
	for _, sh := range []string{"bash", "zsh"} {
		for _, nounset := range []bool{false, true} {
			name := sh
			if nounset {
				name += " set -u"
			}
			t.Run(name, func(t *testing.T) {
				bin, err := exec.LookPath(sh)
				if err != nil {
					t.Skipf("%s not installed", sh)
				}
				script, err := shellInitScript(sh)
				if err != nil {
					t.Fatal(err)
				}
				initPath := filepath.Join(f.dir, "init."+sh)
				os.WriteFile(initPath, []byte(script), 0o644)
				steps := []string{}
				if nounset {
					steps = append(steps, "set -u")
				}
				steps = append(steps,
					". "+initPath,
					`try() { cd "$1" 2>/dev/null; echo "$1 rc=$? ctx=${C4_CONTEXT:-} cwd=${C4_CWD:-}"; }`,
					"try nope.c4m",  // no such c4m
					"try bad.c4m",   // doesn't decode
					"try based.c4m", // names a base
					"try p.c4m",     // good: entered
					"try nope/",     // no such folder in the c4m
					"try sub",       // good: moved
					"try ..",
					"try ..", // out of the c4m
				)
				s := filepath.Join(f.dir, "s."+name)
				os.WriteFile(s, []byte(strings.Join(steps, "\n")+"\n"), 0o644)
				args := []string{s}
				if sh == "zsh" {
					args = []string{"-f", s}
				}
				cmd := exec.Command(bin, args...)
				cmd.Dir = f.dir
				cmd.Env = append(f.env(), "SHELL="+bin)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("%s: %v\n%s", sh, err, out)
				}
				pc4m := filepath.Join(f.dir, "p.c4m")
				lines := strings.Split(strings.TrimSpace(string(out)), "\n")
				want := []struct{ arg, rc string }{
					{"nope.c4m", "1"}, {"bad.c4m", "1"}, {"based.c4m", "1"}, {"p.c4m", "0"},
					{"nope/", "1"}, {"sub", "0"}, {"..", "0"}, {"..", "0"},
				}
				if len(lines) != len(want) {
					t.Fatalf("%d lines, want %d:\n%s", len(lines), len(want), out)
				}
				for i, w := range want {
					if !strings.HasPrefix(lines[i], w.arg+" rc="+w.rc+" ") {
						t.Errorf("line %d: %q, want %s rc=%s", i, lines[i], w.arg, w.rc)
					}
				}
				// A refusal leaves the context as it was.
				for i, w := range []string{"ctx= cwd=", "ctx= cwd=", "ctx= cwd="} {
					if !strings.HasSuffix(lines[i], w) {
						t.Errorf("line %d: %q, a refused cd entered a c4m", i, lines[i])
					}
				}
				if !strings.Contains(lines[3], "ctx="+pc4m) && !strings.HasSuffix(lines[3], "p.c4m cwd=") {
					t.Errorf("cd p.c4m didn't enter it: %q", lines[3])
				}
				if lines[4][strings.Index(lines[4], "ctx="):] != lines[3][strings.Index(lines[3], "ctx="):] {
					t.Errorf("a refused cd within the c4m moved: %q after %q", lines[4], lines[3])
				}
				if !strings.HasSuffix(lines[5], "cwd=sub/") {
					t.Errorf("cd sub didn't move: %q", lines[5])
				}
				if !strings.HasSuffix(lines[7], "ctx= cwd=") {
					t.Errorf("cd .. twice didn't leave the c4m: %q", lines[7])
				}
			})
		}
	}
}
