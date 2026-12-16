package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// A bare NAME is refused when it could mean two things the command accepts:
// NAME.c4m, and NAME itself on disk. Each verb is run, as the built binary
// called by its path, in four states:
//
//	folder+c4m  a folder project/ beside project.c4m
//	file+c4m    a plain file project beside project.c4m
//	folder      only the folder project/
//	c4m         only project.c4m
//
// With both present, the verb is refused (rc 1, the one message, nothing
// changed), except where the command accepts only c4m files and project is
// a folder: then project.c4m is meant. With only one present, every verb
// gives exactly what 1499e41 gave: the same rc, stdout and stderr, and the
// same files afterwards. Where c4sh hands the command to the system's own
// (rm, mv, ls, cat, cp, mkdir), the reference is that command run directly.
//
// Measured on 1.0.27 and 1499e41: with folder+c4m, `cp project Y.c4m:`
// copied the c4m, `cp Y0.c4m: project` and `cp extra.txt project` wrote
// into the c4m, `ls project` listed it and `cd project` entered it, rc 0,
// silently; mv and rm said "cannot move/remove the c4m root".

type bareVerb struct {
	name string
	args []string
	sys  []string // the system command c4sh hands it to, when it does
}

var bareVerbs = []bareVerb{
	{"cp-src", []string{"cp", "project", "Y.c4m:"}, nil},
	{"cp-dst", []string{"cp", "Y0.c4m:", "project"}, nil},
	{"cp-file-dst", []string{"cp", "extra.txt", "project"}, []string{"cp", "extra.txt", "project"}},
	{"mv", []string{"mv", "project", "moved"}, []string{"mv", "project", "moved"}},
	{"rm", []string{"rm", "project"}, []string{"rm", "project"}},
	{"rm-r", []string{"rm", "-r", "project"}, []string{"rm", "-r", "project"}},
	{"rm-rf", []string{"rm", "-rf", "project"}, []string{"rm", "-rf", "project"}},
	{"ls", []string{"ls", "project"}, []string{"ls", "project"}},
	{"cat", []string{"cat", "project"}, []string{"cat", "project"}},
	{"cd", []string{"cd", "project"}, nil},
	{"mkdir", []string{"mkdir", "project"}, []string{"mkdir", "project"}},
	{"pool", []string{"pool", "project", "poolout"}, nil},
}

type bareResult struct {
	rc             int
	stdout, stderr string
	after          string // every path under the run's folder, with c4m paths
}

const (
	refuseFolder = "c4sh: project is ambiguous: it names both the folder project/ and the c4m project.c4m; nothing was done. Use project/ for the folder or project.c4m: for the c4m\n"
	refuseFile   = "c4sh: project is ambiguous: it names both the file ./project and the c4m project.c4m; nothing was done. Use ./project for the file or project.c4m: for the c4m\n"
)

// bareFixture makes the state in a fresh folder and returns it.
func bareFixture(t *testing.T, bin, state string) string {
	t.Helper()
	w := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command(bin, args...)
		cmd.Dir = w
		cmd.Env = bareEnv(w)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fixture: c4sh %v: %v\n%s", args, err, out)
		}
	}
	os.MkdirAll(filepath.Join(w, "home"), 0o755)
	os.MkdirAll(filepath.Join(w, "m", "c4monly"), 0o755)
	os.WriteFile(filepath.Join(w, "m", "c4monly", "m.txt"), []byte("m"), 0o644)
	os.MkdirAll(filepath.Join(w, "y"), 0o755)
	os.WriteFile(filepath.Join(w, "y", "y.txt"), []byte("y"), 0o644)
	run("cp", "m/", "m.c4m:")
	run("cp", "y/", "Y0.c4m:")
	os.RemoveAll(filepath.Join(w, "m"))
	os.RemoveAll(filepath.Join(w, "y"))
	os.WriteFile(filepath.Join(w, "extra.txt"), []byte("e"), 0o644)
	switch state {
	case "folder+c4m", "folder":
		os.MkdirAll(filepath.Join(w, "project", "sub"), 0o755)
		os.WriteFile(filepath.Join(w, "project", "a.txt"), []byte("a"), 0o644)
		os.WriteFile(filepath.Join(w, "project", "sub", "b.txt"), []byte("b"), 0o644)
	case "file+c4m":
		os.WriteFile(filepath.Join(w, "project"), []byte("plain file\n"), 0o644)
	}
	if state == "folder" {
		os.Remove(filepath.Join(w, "m.c4m"))
	} else {
		os.Rename(filepath.Join(w, "m.c4m"), filepath.Join(w, "project.c4m"))
	}
	return w
}

func bareEnv(w string) []string {
	return []string{
		"HOME=" + filepath.Join(w, "home"), "USERPROFILE=" + filepath.Join(w, "home"),
		"C4_STORE=" + filepath.Join(w, "store"), "PATH=/usr/bin:/bin", "TZ=UTC",
		"C4_CONTEXT=", "C4_CWD=",
	}
}

// bareAfter lists the run's folder: each path, and each c4m's paths.
func bareAfter(t *testing.T, w string) string {
	t.Helper()
	var out []string
	filepath.Walk(w, func(p string, info os.FileInfo, err error) error {
		rel, _ := filepath.Rel(w, p)
		if err != nil || p == w || rel == "home" || rel == "store" || strings.HasPrefix(rel, "home/") || strings.HasPrefix(rel, "store/") {
			if err == nil && info.IsDir() && (rel == "home" || rel == "store") {
				return filepath.SkipDir
			}
			return nil
		}
		line := rel
		if info.IsDir() {
			line += "/"
		} else if strings.HasSuffix(rel, ".c4m") {
			if m, err := loadManifest(p); err == nil {
				var ps []string
				for _, e := range m.Entries {
					ps = append(ps, m.EntryPath(e))
				}
				sort.Strings(ps)
				line += "{" + strings.Join(ps, " ") + "}"
			}
		} else if b, err := os.ReadFile(p); err == nil && len(b) <= 32 {
			line += "=" + string(b)
		}
		out = append(out, line)
		return nil
	})
	sort.Strings(out)
	return strings.Join(out, " ")
}

func runIn(w string, name string, args []string) bareResult {
	cmd := exec.Command(name, args...)
	cmd.Dir = w
	cmd.Env = bareEnv(w)
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	err := cmd.Run()
	rc := 0
	if ee, ok := err.(*exec.ExitError); ok {
		rc = ee.ExitCode()
	}
	return bareResult{rc: rc, stdout: undir(o.String(), w), stderr: undir(e.String(), w)}
}

// undir writes the run's folder as {dir}, in either spelling (macOS's
// /var is /private/var).
func undir(s, w string) string {
	if real, err := filepath.EvalSymlinks(w); err == nil {
		s = strings.ReplaceAll(s, real, "{dir}")
	}
	return strings.ReplaceAll(s, w, "{dir}")
}

// bareToday is what 1499e41 gives with only one of the two present, for the
// rows c4sh answers itself (recorded with BARENAME_RECORD; see below).
var bareToday = map[string]bareResult{
	// Recorded from 1499e41 with BARENAME_RECORD=<its binary>.
	"folder/cp-src":   {rc: 0, stdout: "", stderr: "", after: "Y.c4m{a.txt sub/ sub/b.txt} Y0.c4m{y.txt} extra.txt=e project/ project/a.txt=a project/sub/ project/sub/b.txt=b"},
	"folder/cp-dst":   {rc: 0, stdout: "", stderr: "", after: "Y0.c4m{y.txt} extra.txt=e project/ project/a.txt=a project/sub/ project/sub/b.txt=b project/y.txt=y"},
	"folder/cd":       {rc: 0, stdout: "builtin cd \"project\"\n", stderr: "", after: "Y0.c4m{y.txt} extra.txt=e project/ project/a.txt=a project/sub/ project/sub/b.txt=b"},
	"folder/pool":     {rc: 1, stdout: "", stderr: "c4sh: pool: read project: is a directory\n", after: "Y0.c4m{y.txt} extra.txt=e project/ project/a.txt=a project/sub/ project/sub/b.txt=b"},
	"c4m/cp-src":      {rc: 0, stdout: "", stderr: "", after: "Y.c4m{c4monly/ c4monly/m.txt} Y0.c4m{y.txt} extra.txt=e project.c4m{c4monly/ c4monly/m.txt}"},
	"c4m/cp-dst":      {rc: 0, stdout: "", stderr: "", after: "Y0.c4m{y.txt} extra.txt=e project.c4m{c4monly/ c4monly/m.txt y.txt}"},
	"c4m/cp-file-dst": {rc: 0, stdout: "", stderr: "", after: "Y0.c4m{y.txt} extra.txt=e project.c4m{c4monly/ c4monly/m.txt extra.txt}"},
	"c4m/mv":          {rc: 1, stdout: "", stderr: "c4sh: mv: cannot move the c4m root\n", after: "Y0.c4m{y.txt} extra.txt=e project.c4m{c4monly/ c4monly/m.txt}"},
	"c4m/rm":          {rc: 1, stdout: "", stderr: "c4sh: rm: cannot remove the c4m root\n", after: "Y0.c4m{y.txt} extra.txt=e project.c4m{c4monly/ c4monly/m.txt}"},
	"c4m/rm-r":        {rc: 1, stdout: "", stderr: "c4sh: rm: cannot remove the c4m root\n", after: "Y0.c4m{y.txt} extra.txt=e project.c4m{c4monly/ c4monly/m.txt}"},
	"c4m/rm-rf":       {rc: 1, stdout: "", stderr: "c4sh: rm: cannot remove the c4m root\n", after: "Y0.c4m{y.txt} extra.txt=e project.c4m{c4monly/ c4monly/m.txt}"},
	"c4m/ls":          {rc: 0, stdout: "c4monly/\n", stderr: "", after: "Y0.c4m{y.txt} extra.txt=e project.c4m{c4monly/ c4monly/m.txt}"},
	"c4m/cat":         {rc: 1, stdout: "", stderr: "c4sh: cat: project: project.c4m is a c4m file, not a content file; `command cat` prints its text\n", after: "Y0.c4m{y.txt} extra.txt=e project.c4m{c4monly/ c4monly/m.txt}"},
	"c4m/cd":          {rc: 0, stdout: "export C4_CONTEXT=\"{dir}/project.c4m\"\nexport C4_CWD=\"\"\n", stderr: "", after: "Y0.c4m{y.txt} extra.txt=e project.c4m{c4monly/ c4monly/m.txt}"},
	"c4m/mkdir":       {rc: 1, stdout: "", stderr: "c4sh: mkdir: cannot create c4m root\n", after: "Y0.c4m{y.txt} extra.txt=e project.c4m{c4monly/ c4monly/m.txt}"},
	"c4m/pool":        {rc: 0, stdout: "Pool: 1 objects copied, 0 skipped, 0 missing\n", stderr: "", after: "Y0.c4m{y.txt} extra.txt=e poolout/ poolout/extract.sh poolout/project.c4m{c4monly/ c4monly/m.txt} poolout/store/ poolout/store/c45pobDi6LPKz4jFzNrtmgst1AnWECYnp78Tfrf5r9mz54k86ZNaa2yKhvvD1v552eRabtQFRjX9HuuHK8qv5Sxv8h=m project.c4m{c4monly/ c4monly/m.txt}"},
}

func TestBareNameEveryVerb(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs the system's own rm, mv, ls, cat, cp and mkdir")
	}
	bin := os.Getenv("BARENAME_RECORD")
	if bin == "" {
		bin = buildC4sh(t)
	}
	var record []string
	for _, state := range []string{"folder+c4m", "file+c4m", "folder", "c4m"} {
		for _, v := range bareVerbs {
			t.Run(state+"/"+v.name, func(t *testing.T) {
				w := bareFixture(t, bin, state)
				before := bareAfter(t, w)
				got := runIn(w, bin, v.args)
				got.after = bareAfter(t, w)
				key := state + "/" + v.name
				switch {
				case state == "folder+c4m" && v.name == "pool":
					// pool takes only c4m files; a folder is not one, so
					// project.c4m is meant.
					if got.rc != 0 || got.stderr != "" || !strings.HasPrefix(got.stdout, "Pool: 1 objects copied") {
						t.Errorf("pool with a folder beside the c4m: rc %d, stdout %q, stderr %q; want the c4m pooled", got.rc, got.stdout, got.stderr)
					}
				case state == "folder+c4m" || state == "file+c4m":
					want := refuseFolder
					if state == "file+c4m" {
						want = refuseFile
					}
					if got.rc != 1 || got.stdout != "" || got.stderr != want || got.after != before {
						t.Errorf("both present: rc %d, stdout %q, stderr %q, changed %v; want rc 1, nothing on stdout, %q, nothing changed",
							got.rc, got.stdout, got.stderr, got.after != before, want)
					}
				case v.sys != nil && state == "folder":
					// Handed to the system's own command: compare with it run
					// directly in a twin of the state.
					tw := bareFixture(t, bin, state)
					ref := runIn(tw, "/bin/"+v.sys[0], v.sys[1:])
					if _, err := os.Stat("/bin/" + v.sys[0]); err != nil {
						ref = runIn(tw, "/usr/bin/"+v.sys[0], v.sys[1:])
					}
					ref.after = bareAfter(t, tw)
					ref.stdout = undir(ref.stdout, tw)
					ref.stderr = undir(ref.stderr, tw)
					if got.rc != ref.rc || got.stdout != ref.stdout || got.stderr != ref.stderr || got.after != strings.ReplaceAll(ref.after, tw, w) {
						t.Errorf("handed to %v: got rc %d %q %q after %s\nthe command itself: rc %d %q %q after %s",
							v.sys, got.rc, got.stdout, got.stderr, got.after, ref.rc, ref.stdout, ref.stderr, ref.after)
					}
				default:
					if os.Getenv("BARENAME_RECORD") != "" {
						record = append(record, fmt.Sprintf("\t%q: {rc: %d, stdout: %q, stderr: %q, after: %q},", key, got.rc, got.stdout, got.stderr, got.after))
						return
					}
					want, ok := bareToday[key]
					if !ok {
						t.Fatalf("no recorded result for %s", key)
					}
					if got != want {
						t.Errorf("only one present must be unchanged:\n  got  %+v\n  want %+v", got, want)
					}
				}
			})
		}
	}
	if len(record) > 0 {
		fmt.Println(strings.Join(record, "\n"))
	}
}

// rsync push takes only c4m files, as pool does. Its remote side is not run
// here (RSYNC_RSH is false, so the first remote call fails); what is checked
// is which file it took, before that call.
func TestBareNameRsyncPush(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses the system rsync")
	}
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync is not installed")
	}
	bin := buildC4sh(t)
	for _, c := range []struct {
		state, wantIn, notIn string
	}{
		{"folder+c4m", "remote", "ambiguous"},
		{"file+c4m", "", ""},
		{"folder", "c4sh: rsync: read project: is a directory\n", "ambiguous"},
		{"c4m", "remote", "ambiguous"},
	} {
		t.Run(c.state, func(t *testing.T) {
			w := bareFixture(t, bin, c.state)
			cmd := exec.Command(bin, "rsync", "project", "fakehost:deliveries/")
			cmd.Dir = w
			cmd.Env = append(bareEnv(w), "RSYNC_RSH=/usr/bin/false")
			var e bytes.Buffer
			cmd.Stderr = &e
			cmd.Run()
			got := e.String()
			if c.state == "file+c4m" {
				if got != refuseFile {
					t.Errorf("stderr %q, want %q", got, refuseFile)
				}
				return
			}
			if !strings.Contains(got, c.wantIn) || (c.notIn != "" && strings.Contains(got, c.notIn)) {
				t.Errorf("stderr %q: want it to hold %q and not %q", got, c.wantIn, c.notIn)
			}
		})
	}
}

// The two spellings the refusal names each pick one, with both present.
func TestBareNameSpellingsPickOne(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs the system's own ls and cat")
	}
	bin := buildC4sh(t)
	w := bareFixture(t, bin, "folder+c4m")
	if got := runIn(w, bin, []string{"ls", "project/"}); got.rc != 0 || got.stdout != runIn(w, "/bin/ls", []string{"project/"}).stdout {
		t.Errorf("ls project/: %+v; want the folder, as ls lists it", got)
	}
	if got := runIn(w, bin, []string{"ls", "project.c4m:"}); got.rc != 0 || got.stdout != "c4monly/\n" {
		t.Errorf("ls project.c4m:: %+v; want the c4m's root", got)
	}
	w = bareFixture(t, bin, "file+c4m")
	if got := runIn(w, bin, []string{"cat", "./project"}); got.rc != 0 || got.stdout != "plain file\n" {
		t.Errorf("cat ./project: %+v; want the file", got)
	}
	if got, want := runIn(w, bin, []string{"ls", "./project"}), runIn(w, "/bin/ls", []string{"./project"}); got.rc != 0 || got.stdout != want.stdout {
		t.Errorf("ls ./project: %+v; want the file, as ls lists it (%+v)", got, want)
	}
	if got := runIn(w, bin, []string{"ls", "project.c4m:"}); got.rc != 0 || got.stdout != "c4monly/\n" {
		t.Errorf("ls project.c4m:: %+v; want the c4m's root", got)
	}
}

// A name before a colon names a c4m. A folder is not one, so with a folder
// project/ beside project.c4m, project: is project.c4m; a plain file
// project could itself be a c4m, so beside project.c4m it is refused.
func TestBareNameBeforeAColon(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shares the fixture of the other bare-name tests")
	}
	bin := buildC4sh(t)
	w := bareFixture(t, bin, "folder+c4m")
	if got := runIn(w, bin, []string{"ls", "project:"}); got.rc != 0 || got.stdout != "c4monly/\n" || got.stderr != "" {
		t.Errorf("ls project: with a folder beside the c4m: %+v; want the c4m's root", got)
	}
	w = bareFixture(t, bin, "file+c4m")
	if got := runIn(w, bin, []string{"ls", "project:"}); got.rc != 1 || got.stdout != "" || got.stderr != refuseFile {
		t.Errorf("ls project: with a file beside the c4m: %+v; want the refusal", got)
	}
	w = bareFixture(t, bin, "c4m")
	if got := runIn(w, bin, []string{"ls", "project:"}); got.rc != 0 || got.stdout != "c4monly/\n" {
		t.Errorf("ls project: with only the c4m: %+v; want the c4m's root", got)
	}
}
