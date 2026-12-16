package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// cp with a c4m on either side reads only the flags whose meaning it
// gives: -r and -R (a c4m copy is always recursive), -f (cp never prompts,
// and an overwrite is kept or refused whatever it says), -P (links are
// copied as links), -p and -a (cp keeps what a c4m holds, mode and
// modification time, with or without them) and -X (a c4m holds no extended
// attributes). Every other flag is refused before anything is done,
// naming it, exit 1. Combined letters are judged one by one; "--" ends the
// options. A copy with no c4m on either side goes to the system cp with
// its arguments untouched. Through 1.0.27 every flag was dropped without a
// word, so cp -n X.c4m: DIR/ still wrote over and removed DIR's files.

var refusedCpFlags = []string{
	"-n", "-i", "-u", "-v", "-L", "-H", "-l", "-s", "-x", "-c", "-t", "-T",
	"-rn", "-Rv", "-ai", "--recursive", "--no-clobber", "--delete",
}

// cpFlagSnapshot is every file under paths and the bytes of every c4m.
func cpFlagSnapshot(t *testing.T, f *keepFixture, paths ...string) map[string]string {
	t.Helper()
	all := map[string]string{}
	for _, p := range paths {
		for k, v := range filesUnder(t, p) {
			all[p+"|"+k] = v
		}
	}
	for _, c := range []string{f.c4m, filepath.Join(f.dir, "Y.c4m")} {
		b, _ := os.ReadFile(c)
		all[c] = string(b)
	}
	return all
}

// Each refused flag, in each direction, leaves the source, the destination
// and every c4m byte for byte as they were.
func TestCpRefusesFlagsItDoesNotGiveAMeaning(t *testing.T) {
	f := newKeepFixture(t)
	d := f.dest(t, "D")
	y := filepath.Join(f.dir, "Y.c4m")
	runCp([]string{f.c4m + ":", y + ":"})
	for _, flag := range refusedCpFlags {
		for _, args := range [][]string{
			{flag, f.c4m + ":", d + "/"},          // extract
			{flag, f.src + "/", y + ":"},          // capture
			{flag, f.c4m + ":", y + ":sub/"},      // c4m to c4m
			{f.c4m + ":b", flag, d + "/b"},        // a flag among the operands
			{flag, f.src + "/", y + ":", d + "/"}, // several destinations
		} {
			before := cpFlagSnapshot(t, f, f.src, d)
			stderr, code := stderrOf(t, func() { runCp(args) })
			if code != 1 {
				t.Errorf("cp %v: exit %d, want 1", args, code)
			}
			name := flag
			if !strings.HasPrefix(flag, "--") && len(flag) > 2 {
				name = "-" + flag[len(flag)-1:] // the refused letter
			}
			if !strings.Contains(stderr, name) {
				t.Errorf("cp %v: stderr doesn't name %s: %q", args, name, stderr)
			}
			if after := cpFlagSnapshot(t, f, f.src, d); !equalMaps(before, after) {
				t.Errorf("cp %v changed something", args)
			}
		}
	}
}

func equalMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

// The accepted flags, alone and combined, give exactly what no flag gives,
// in each direction.
func TestCpAcceptedFlagsBehaveAsNoFlags(t *testing.T) {
	for _, flag := range []string{"-r", "-R", "-f", "-P", "-p", "-a", "-X", "-rf", "-Rp", "-aX"} {
		results := map[string][3]string{}
		for _, with := range []string{"", flag} {
			f := newKeepFixture(t)
			flags := []string{}
			if with != "" {
				flags = []string{with}
			}
			// extract onto an existing folder
			d := f.dest(t, "D")
			if _, code := stderrOf(t, func() { runCp(append(flags, f.c4m+":", d+"/")) }); code != -1 {
				t.Fatalf("cp %q extract: exit %d", with, code)
			}
			// capture, and c4m to c4m
			y := filepath.Join(f.dir, "Y.c4m")
			if _, code := stderrOf(t, func() { runCp(append(flags, f.src+"/", y+":")) }); code != -1 {
				t.Fatalf("cp %q capture: exit %d", with, code)
			}
			z := filepath.Join(f.dir, "Z.c4m")
			if _, code := stderrOf(t, func() { runCp(append(flags, y+":", z+":sub/")) }); code != -1 {
				t.Fatalf("cp %q c4m to c4m: exit %d", with, code)
			}
			yb, _ := os.ReadFile(y)
			zb, _ := os.ReadFile(z)
			results[with] = [3]string{scanText(t, d), string(yb), string(zb)}
		}
		if results[""] != results[flag] {
			t.Errorf("cp %s differs from cp:\n%v\n%v", flag, results[flag], results[""])
		}
	}
}

// "--" ends the options: what follows is an operand even when it starts
// with a dash.
func TestCpDoubleDashEndsTheOptions(t *testing.T) {
	f := newKeepFixture(t)
	t.Chdir(f.dir)
	stderr, code := stderrOf(t, func() { runCp([]string{"-R", "--", f.c4m + ":", "-out/"}) })
	if code != -1 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	sameFiles(t, "-out", filesUnder(t, filepath.Join(f.dir, "-out")), map[string]string{"a": "target-a", "b": "new-b"})
}

// With no c4m on either side the system cp runs, given every argument as
// typed: -n there keeps the existing file.
func TestCpWithNoC4mPassesFlagsToTheSystemCp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no system cp")
	}
	if _, err := exec.LookPath("cp"); err != nil {
		t.Skip("no cp on PATH")
	}
	r := newBaseRun(t)
	os.WriteFile(filepath.Join(r.dir, "from"), []byte("new"), 0o644)
	os.WriteFile(filepath.Join(r.dir, "to"), []byte("old"), 0o644)
	// the system cp -n exits 0 (GNU) or 1 (BSD) when it keeps the file
	stderr, code := r.run(t, nil, "cp", "-n", "from", "to")
	if (code != 0 && code != 1) || strings.Contains(stderr, "c4sh") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if b, _ := os.ReadFile(filepath.Join(r.dir, "to")); string(b) != "old" {
		t.Errorf("to = %q: the system cp did not get -n", b)
	}
}
