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

// shell-init works in a shell running `set -u` (nounset), bash and zsh
// alike: loading it, every wrapper, the prompt helper, and cd into a c4m
// and back out, where c4sh unsets C4_CONTEXT. Through 1.0.26 every wrapper
// and the prompt helper stopped with "C4_CONTEXT: unbound variable"; on
// the 1.0.27 line before this change, loading it failed in bash
// (ZSH_VERSION) and in zsh (aliases[cat]).
func TestShellInitWorksUnderNounset(t *testing.T) {
	c4sh := buildC4sh(t)
	dir := t.TempDir()
	tree := filepath.Join(dir, "tree")
	os.MkdirAll(tree, 0o755)
	os.WriteFile(filepath.Join(tree, "a"), []byte("a\n"), 0o644)
	m, err := scan.NewGenerator().GenerateFromPath(tree)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c4m.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "p.c4m"), b, 0o644)
	plain := filepath.Join(dir, "plain")
	os.MkdirAll(plain, 0o755)

	for _, sh := range []string{"bash", "zsh"} {
		t.Run(sh, func(t *testing.T) {
			bin, err := exec.LookPath(sh)
			if err != nil {
				t.Skipf("%s not installed", sh)
			}
			script, err := shellInitScript(sh)
			if err != nil {
				t.Fatal(err)
			}
			initPath := filepath.Join(dir, "init."+sh)
			os.WriteFile(initPath, []byte(script), 0o644)
			steps := []string{
				"set -u",
				". " + initPath,
				"ls " + plain + " >/dev/null", // a wrapper outside a c4m
				"x=$(__c4sh_context)",         // the prompt helper outside
				"cd p.c4m",                    // into a c4m
				"x=$(__c4sh_context)",         // the prompt helper inside
				"cd ..",                       // out again: C4_CONTEXT unset
				"ls " + plain + " >/dev/null", // a wrapper after the unset
				"echo DONE",
			}
			s := filepath.Join(dir, "s."+sh)
			os.WriteFile(s, []byte(strings.Join(steps, "\n")+"\n"), 0o644)
			args := []string{s}
			if sh == "zsh" {
				args = []string{"-f", s} // no user startup files
			}
			cmd := exec.Command(bin, args...)
			cmd.Dir = dir
			cmd.Env = []string{"HOME=" + dir, "SHELL=" + bin, "TZ=UTC",
				"PATH=" + filepath.Dir(c4sh) + string(os.PathListSeparator) + os.Getenv("PATH")}
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.HasSuffix(string(out), "DONE\n") || strings.Contains(string(out), "unbound") || strings.Contains(string(out), "not set") {
				t.Errorf("shell-init under %s with set -u: err %v, output:\n%s", sh, err, out)
			}
		})
	}
}
