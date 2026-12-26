package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Avalanche-io/c4"
	"github.com/Avalanche-io/c4/c4m"
	c4store "github.com/Avalanche-io/c4/store"
)

// poolResult holds counters from a pool operation.
type poolResult struct {
	Copied  int
	Skipped int
	Missing int
	// MissingEntries names each missing object: its path in the c4m and
	// its C4 ID.
	MissingEntries []string
}

// runPool implements "c4sh pool <c4m> <dir>" — bundle a c4m file with all
// its referenced store objects into a self-contained portable directory.
//
// Result:
//
//	<dir>/
//	  <name>.c4m       (copy of the manifest)
//	  store/           (TreeStore with only referenced objects)
//	  extract.sh       (self-extracting shell script)
func runPool(args []string) {
	if len(args) < 2 {
		die("pool: usage: c4sh pool <file.c4m> <output-dir>")
	}

	c4mPath := args[0]
	if f, ok := c4mForBareName(c4mPath, c4mFiles); ok {
		c4mPath = f
	}

	outDir := args[1]

	// Load manifest
	m, err := loadManifest(c4mPath)
	if err != nil {
		die("pool: %v", err)
	}

	// Open source store
	src, err := openStore()
	if err != nil {
		die("pool: %v", err)
	}

	res, err := poolManifest(m, src, c4mPath, outDir)
	if err != nil {
		die("pool: %v", err)
	}

	for _, miss := range res.MissingEntries {
		fmt.Fprintf(os.Stderr, "c4sh: pool: %s\n", miss)
	}
	fmt.Printf("Pool: %d objects copied, %d skipped, %d missing\n", res.Copied, res.Skipped, res.Missing)
	if res.Missing > 0 {
		osExit(1)
	}
}

// poolManifest bundles a manifest and its store objects into outDir.
// It copies referenced objects from src into a new TreeStore at outDir/store,
// copies the c4m file, and generates extract.sh.
func poolManifest(m *c4m.Manifest, src c4store.Store, c4mPath, outDir string) (poolResult, error) {
	poolStorePath := filepath.Join(outDir, "store")
	dst, err := c4store.NewTreeStore(poolStorePath)
	if err != nil {
		return poolResult{}, fmt.Errorf("create pool store: %v", err)
	}

	var res poolResult
	seen := make(map[c4.ID]bool)
	// Objects are read through a check of their bytes against the C4 ID
	// asked for: bytes that are not it fail the copy, so nothing enters
	// the bundle under another ID. Through 1.0.26 they went in under
	// their own ID and the object was counted as copied.
	checked := c4store.NewValidating(src)

	// bundle copies one object into the bundle's store, or counts it
	// missing under name (its path in the c4m).
	bundle := func(id c4.ID, what, name string) error {
		if seen[id] {
			return nil
		}
		seen[id] = true
		if dst.Has(id) {
			res.Skipped++
			return nil
		}
		rc, err := checked.Open(id)
		if err != nil {
			res.Missing++
			no := contentNotHere(name, id, err)
			no.what = what
			res.MissingEntries = append(res.MissingEntries, no.Error())
			return nil
		}
		defer rc.Close()
		if _, err := dst.Put(rc); err != nil {
			if errors.Is(err, c4store.ErrInvalidID) {
				res.Missing++
				res.MissingEntries = append(res.MissingEntries, name+" "+id.String()+" (the store's bytes are not this C4 ID)")
				return nil
			}
			return fmt.Errorf("store %s: %v", id, err)
		}
		res.Copied++
		return nil
	}

	// The bundle holds what every folder holds. A folder the c4m gives as
	// one line is opened to find it, and its listing goes in too, since
	// the c4m in the bundle still has it as one line. A listing that isn't
	// local is counted missing. Through 1.0.28 such a folder's listing
	// went in and its files didn't, with "0 missing", and extract.sh
	// wrote the folder empty.
	m = m.Copy()
	opened, _ := (&lister{s: src, opened: true}).openUnder(m, nil)

	for _, e := range m.Entries {
		if e.C4ID.IsNil() {
			continue
		}
		if opened[e] || poolNeedsObject(m, e) {
			what := "content"
			if e.IsDir() || e.IsSequence {
				what = "listing" // a range's ID list names its frames as a listing does
			}
			if err := bundle(e.C4ID, what, m.EntryPath(e)); err != nil {
				return res, err
			}
		}
		if !e.IsSequence {
			continue
		}
		// A range's ID list names its frames' content, which the bundle
		// needs like any file's.
		dir := path.Dir(m.EntryPath(e))
		for _, f := range rangeFrames(m, e, src) {
			if f.C4ID.IsNil() {
				continue
			}
			if err := bundle(f.C4ID, "content", path.Join(dir, f.Name)); err != nil {
				return res, err
			}
		}
	}

	// Copy the c4m file
	c4mDest := filepath.Join(outDir, filepath.Base(c4mPath))
	if err := copyFile(c4mPath, c4mDest); err != nil {
		return res, fmt.Errorf("copy manifest: %v", err)
	}

	// Generate self-extracting script
	if err := writeExtractScript(outDir, filepath.Base(c4mPath), m, src); err != nil {
		return res, fmt.Errorf("write extract.sh: %v", err)
	}

	return res, nil
}

// poolNeedsObject reports whether a bundle needs e's C4 ID from the store.
// The bundle carries its c4m, and a listing travels with the c4m that
// describes it: a folder whose children the c4m lists, a known-empty
// folder, and a range whose ID list the c4m holds inline need nothing
// more. File content does, and so does a folder listed without its
// children or a range whose ID list isn't inline: those are addressed
// by their C4 ID, like any content.
func poolNeedsObject(m *c4m.Manifest, e *c4m.Entry) bool {
	switch {
	case e.IsDir():
		return len(m.Children(e)) == 0 && e.C4ID != emptyID
	case e.IsSequence:
		_, inline := m.RangeData[e.C4ID]
		return !inline
	}
	return true
}

// rangeFrames returns a folded range's frames, each with its own C4 ID,
// as the library expands them from the range's ID list: inline in the c4m,
// or else the store object the range's C4 ID addresses. Without the list
// there are no frames to name, as a folder whose listing isn't available
// has no children to name. A range is never expanded into frames carrying
// its own C4 ID, which names the list and no frame.
func rangeFrames(m *c4m.Manifest, e *c4m.Entry, src c4store.Store) []*c4m.Entry {
	list, ok := m.RangeData[e.C4ID]
	if !ok {
		if src == nil {
			return nil
		}
		rc, err := src.Open(e.C4ID)
		if err != nil {
			return nil
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil || !c4m.IsIDListContent(b) {
			return nil
		}
		list = string(b)
	}

	one := c4m.NewManifest()
	r := *e
	r.Depth = 0
	one.AddEntry(&r)
	one.RangeData = map[c4.ID]string{e.C4ID: list}
	expanded, _, err := c4m.NewSequenceExpander(c4m.SequenceEmbedded).ExpandManifest(one)
	if err != nil {
		return nil
	}
	var frames []*c4m.Entry
	for _, f := range expanded.Entries {
		if f.IsSequence || f.C4ID == e.C4ID {
			continue
		}
		frames = append(frames, f)
	}
	return frames
}

// emptyID is the C4 ID of no bytes: an empty file's content and an empty
// folder's listing.
var emptyID = c4.Identify(strings.NewReader(""))

// copyFile copies a regular file: written beside dst, synced, and renamed
// over it, so dst is either the whole copy or as it was. Through 1.0.26 it
// truncated dst first, so an interrupted copy left it empty or cut short.
func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp, err := os.CreateTemp(filepath.Dir(dst), ".c4sh-copy-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	// The mode os.Create gave: an existing dst's own, else the platform
	// default.
	mode := defaultFileMode
	if info, err := os.Stat(dst); err == nil {
		mode = info.Mode().Perm()
	}
	os.Chmod(tmpPath, mode)
	if err := os.Rename(tmpPath, dst); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return nil
}

// writeExtractScript generates a portable shell script that materializes
// the c4m contents using only standard Unix tools — no c4 installation required.
// All paths are shell-escaped to prevent injection from malicious entry names.
//
// A folded range is written as its frames, one copy each: the names come
// from the range expression and the content from each frame's C4 ID, as
// the library expands them from the range's ID list (inline, or in src).
// The bundle carries every frame (poolManifest). Without the list there are
// no frames to name, so the script says so and fails. A range of symbolic
// links is refused: its folded line gives the members' targets only as one
// range expression, not one by one.
func writeExtractScript(outDir, c4mName string, m *c4m.Manifest, src c4store.Store) error {
	scriptPath := filepath.Join(outDir, "extract.sh")
	f, err := os.OpenFile(scriptPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return err
	}
	defer f.Close()

	safeName := shellEscape(strings.TrimSuffix(c4mName, ".c4m"))

	fmt.Fprintf(f, "#!/bin/sh\n")
	fmt.Fprintf(f, "# Self-extracting script generated by c4sh pool.\n")
	fmt.Fprintf(f, "# No c4 installation required.\n")
	fmt.Fprintf(f, "# Not using set -e: a missing store object warns and the rest is still\n")
	fmt.Fprintf(f, "# written; the exit status is 1 if anything failed.\n")
	fmt.Fprintf(f, "DIR=\"$(cd \"$(dirname \"$0\")\" && pwd)\"\n")
	fmt.Fprintf(f, "STORE=\"$DIR/store\"\n")
	// The default is a plain assignment: inside "${1:-...}" the quotes
	// shellEscape adds would be literal characters of the folder name.
	fmt.Fprintf(f, "OUT=./%s\n", safeName)
	fmt.Fprintf(f, "if [ -n \"$1\" ]; then OUT=\"$1\"; fi\n")
	fmt.Fprintf(f, "STATUS=0\n")
	fmt.Fprintf(f, "echo 'Extracting to '\"$OUT\"' ...'\n")
	// Root-level files go straight into $OUT, so it must exist first.
	fmt.Fprintf(f, "mkdir -p \"$OUT\" || exit 1\n")

	// Build directory creation commands and file copy commands
	var dirStack []string
	for _, e := range m.Entries {
		fullPath := shellEscape(buildPath(dirStack, e))

		if e.IsDir() {
			for len(dirStack) > e.Depth {
				dirStack = dirStack[:len(dirStack)-1]
			}
			dirStack = append(dirStack, strings.TrimSuffix(e.Name, "/"))
			fmt.Fprintf(f, "mkdir -p \"$OUT\"/%s || STATUS=1\n", fullPath)
			continue
		}

		if e.IsSequence {
			rangePath := buildPath(dirStack, e)
			if e.IsSymlink() {
				fmt.Fprintf(f, "echo %s >&2; STATUS=1\n", shellEscape("error: "+rangePath+
					": a range of symbolic links is not extracted: its folded line gives the members' targets only as one range expression"))
				continue
			}
			frames := rangeFrames(m, e, src)
			if len(frames) == 0 {
				fmt.Fprintf(f, "echo %s >&2; STATUS=1\n", shellEscape("warning: "+rangePath+
					": no ID list for this range in the bundle, so its frames can't be named"))
				continue
			}
			dir := path.Dir(rangePath)
			for _, fr := range frames {
				if fr.C4ID.IsNil() {
					continue
				}
				writeCopy(f, shellEscape(path.Join(dir, fr.Name)), fr.C4ID)
			}
			continue
		}

		if e.C4ID.IsNil() {
			continue
		}
		writeCopy(f, fullPath, e.C4ID)
	}

	fmt.Fprintf(f, "if [ \"$STATUS\" -ne 0 ]; then echo 'Done, with errors.' >&2; exit 1; fi\n")
	fmt.Fprintf(f, "echo 'Done.'\n")
	return nil
}

// writeCopy writes the script lines that copy the store object id to
// $OUT/<fullPath> (already shell-escaped), or warn that it is missing. C4
// IDs are base58 only, safe in the shell; the object is found anywhere in
// the bundle's store trie.
func writeCopy(f io.Writer, fullPath string, id c4.ID) {
	idStr := id.String()
	fmt.Fprintf(f, "SRC=$(find \"$STORE\" -name '%s' -print -quit 2>/dev/null)\n", idStr)
	fmt.Fprintf(f, "if [ -n \"$SRC\" ]; then cp \"$SRC\" \"$OUT\"/%s || STATUS=1; else echo \"warning: missing %s\" >&2; STATUS=1; fi\n", fullPath, idStr)
}

// shellEscape wraps a string in single quotes, escaping any embedded single
// quotes with the '\'' idiom. This is safe for POSIX sh.
func shellEscape(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// buildPath reconstructs a file path from the directory stack and entry.
func buildPath(dirStack []string, e *c4m.Entry) string {
	parts := make([]string, 0, len(dirStack)+1)
	for i := 0; i < e.Depth && i < len(dirStack); i++ {
		parts = append(parts, dirStack[i])
	}
	parts = append(parts, strings.TrimSuffix(e.Name, "/"))
	return path.Join(parts...)
}
