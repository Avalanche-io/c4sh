package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/Avalanche-io/c4"
	"github.com/Avalanche-io/c4/c4m"
	c4store "github.com/Avalanche-io/c4/store"
)

// loadManifest reads and decodes a c4m file. Every c4sh verb that reads
// a c4m as a tree reads it here, so this is where one that names a base is
// refused (baseError).
func loadManifest(c4mPath string) (*c4m.Manifest, error) {
	data, err := os.ReadFile(c4mPath)
	if err != nil {
		return nil, err
	}
	if base, ok := namedBase(data); ok {
		return nil, baseError{c4mPath, base}
	}
	return c4m.NewDecoder(bytes.NewReader(data)).Decode()
}

// namedBase reports the base a c4m names: the C4 ID on its first line that
// counts, as core's decoder finds it. That is the first line that isn't
// blank (spaces only) and isn't an inline range ID list (a run of whole C4
// IDs longer than one), when it is a bare C4 ID; the ID is parsed with
// core's own parser.
//
// This is c4sh reading c4m text itself, which it otherwise never does. It
// is here only because the decoder in c4sh's pinned core has no answer to
// give under a chain: after the second section it returns a manifest with
// Base empty. Where the decoder does record a base, this agrees with it
// (TestNamedBaseAgreesWithTheDecoder). At the pin move to a core whose
// decoder refuses or resolves every based c4m (core #232), this is replaced
// by the decoder's own answer.
func namedBase(data []byte) (c4.ID, bool) {
	for _, raw := range bytes.Split(data, []byte("\n")) {
		line := bytes.TrimSpace(raw)
		if len(line) == 0 || inlineIDList(line) {
			continue
		}
		if len(line) != 90 {
			return c4.ID{}, false
		}
		id, err := c4.Parse(string(line))
		if err != nil {
			return c4.ID{}, false
		}
		return id, true
	}
	return c4.ID{}, false
}

// inlineIDList reports whether line is a run of two or more whole C4 IDs:
// a folded range's ID list, which the decoder skips as it looks for a base.
func inlineIDList(line []byte) bool {
	if len(line) <= 90 || len(line)%90 != 0 {
		return false
	}
	for i := 0; i < len(line); i += 90 {
		if _, err := c4.Parse(string(line[i : i+90])); err != nil {
			return false
		}
	}
	return true
}

// baseError refuses a c4m whose first line names a base: the C4 ID of an
// earlier description that the rest of the file changes. c4sh does not
// read the base, so the rest is not the whole tree. Through 1.0.26 every
// verb took it for the whole tree: cp to a folder removed the files only
// the base holds, rc 0, and the verbs that rewrite a c4m saved it without
// its base line.
type baseError struct {
	path string
	base c4.ID
}

func (e baseError) Error() string {
	return fmt.Sprintf("%s names a base (%s): its first line is an earlier description's C4 ID, which c4sh does not read, so the rest is not the whole tree; nothing was changed. Use a c4m that holds the whole tree instead", e.path, e.base)
}

// saveManifest atomically writes a manifest to a c4m file: beside it, then
// renamed over it. An existing c4m keeps its own mode and a new one gets
// the mode os.Create gives (defaultFileMode); through 1.0.26 both came out
// 0600, the temporary file's mode, so any edit made a shared c4m unreadable
// to its group and others. A c4m that can't be written is refused and left
// as it was; through 1.0.26 a read-only c4m was replaced, since a rename
// needs only its folder writable, and came out 0600.
func saveManifest(c4mPath string, m *c4m.Manifest) error {
	mode := defaultFileMode
	if info, err := os.Stat(c4mPath); err == nil {
		mode = info.Mode().Perm()
		f, err := os.OpenFile(c4mPath, os.O_WRONLY, 0)
		if err != nil {
			return fmt.Errorf("%s can't be written (%v); it was left as it was", c4mPath, err)
		}
		f.Close()
	}
	tmp, err := os.CreateTemp(filepath.Dir(c4mPath), ".c4sh-*.c4m")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()

	enc := c4m.NewEncoder(tmp)
	if err := enc.Encode(m); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	tmp.Close()
	if err := os.Chmod(tmpPath, mode); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, c4mPath); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return nil
}

// errNoStore is what every command that needs a store says when none is
// configured: c4's own advice (core's notStoredNote). Run in a terminal,
// c4 id -s offers to make ~/.c4/store and writes ~/.c4/config, which c4sh
// reads. Through 1.0.27 it said "add store to ~/.c4/config".
var errNoStore = errors.New("no content store is configured; set C4_STORE, or run c4 id -s in a terminal")

// openStore opens the configured content store.
// Supports local filesystem, S3, and multi-store configurations.
func openStore() (c4store.Store, error) {
	s, err := c4store.OpenStore()
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errNoStore
	}
	return s, nil
}

// resolveContextPath resolves a user path within the current c4m context.
// If the user is in a c4m context (C4_CONTEXT set), relative paths are
// resolved against C4_CWD. Returns (c4mFile, subPath).
func resolveContextPath(userPath string) (c4mFile string, subPath string) {
	// Explicit c4m path (has colon or .c4m suffix)
	if strings.Contains(userPath, ":") || strings.HasSuffix(userPath, ".c4m") {
		return splitC4mPath(userPath)
	}

	// Check if path.c4m exists (extension-free reference)
	if _, err := os.Stat(userPath + ".c4m"); err == nil {
		return userPath + ".c4m", ""
	}

	// If in c4m context, resolve relative to current c4m position
	ctx := os.Getenv("C4_CONTEXT")
	cwd := os.Getenv("C4_CWD")
	if ctx != "" {
		resolved := path.Clean(path.Join(cwd, userPath))
		if resolved == "." {
			resolved = ""
		}
		return ctx, resolved
	}

	// Not a c4m path
	return "", userPath
}

// findEntry finds an entry in a manifest by its full path.
// Returns nil if not found or if subPath is empty (root level).
func findEntry(m *c4m.Manifest, subPath string) *c4m.Entry {
	if subPath == "" {
		return nil // root level
	}
	return m.GetEntry(subPath)
}

// entriesAtPath returns direct children at a given path within the manifest.
// An empty subPath returns root-level entries. The subPath should not have
// a leading slash (e.g., "shots/010/" not "/shots/010/").
func entriesAtPath(m *c4m.Manifest, subPath string) []*c4m.Entry {
	if subPath == "" {
		return m.Root()
	}
	// Ensure directory paths end with /
	dirPath := subPath
	if !strings.HasSuffix(dirPath, "/") {
		dirPath += "/"
	}
	e := m.GetEntry(dirPath)
	if e == nil {
		return nil
	}
	return m.Children(e)
}

// entryFullPath returns the full path of an entry, stripping the
// trailing slash for directories.
func entryFullPath(m *c4m.Manifest, e *c4m.Entry) string {
	return strings.TrimSuffix(m.EntryPath(e), "/")
}

// takeSubtree removes e and every entry below it from m and returns them in
// walk order. A c4m lists a folder's descendants directly after its line,
// each deeper than it, so the subtree is the run of entries that follows e
// until one is at e's depth or shallower.
func takeSubtree(m *c4m.Manifest, e *c4m.Entry) []*c4m.Entry {
	i := entryIndex(m, e)
	j := i + 1
	for j < len(m.Entries) && m.Entries[j].Depth > e.Depth {
		j++
	}
	block := append([]*c4m.Entry(nil), m.Entries[i:j]...)
	m.Entries = append(m.Entries[:i:i], m.Entries[j:]...)
	m.InvalidateIndex()
	return block
}

// placeSubtree puts block (an entry and its descendants in walk order,
// depths already set for the new place) under parent, or at the root when
// parent is nil, and restores canonical order. The c4m package works out
// an entry's parent from where it sits in Entries, so the block goes
// directly after the parent's line: appended to the end, or left where it
// was with only its depth changed, it would land under whichever folder
// happened to precede it.
func placeSubtree(m *c4m.Manifest, parent *c4m.Entry, block []*c4m.Entry) {
	at := 0
	if parent != nil {
		at = entryIndex(m, parent) + 1
	}
	entries := make([]*c4m.Entry, 0, len(m.Entries)+len(block))
	entries = append(entries, m.Entries[:at]...)
	entries = append(entries, block...)
	entries = append(entries, m.Entries[at:]...)
	m.Entries = entries
	m.InvalidateIndex()
	m.SortEntries()
}

func entryIndex(m *c4m.Manifest, e *c4m.Entry) int {
	for i, x := range m.Entries {
		if x == e {
			return i
		}
	}
	panic("c4sh: entry is not in the c4m")
}

// rederiveDirs re-derives the size and C4 ID of each folder in dirs and of
// all its ancestors. Both are functions of a folder's listed children (the
// spec's "Computing Directory C4 IDs"), so an edit below a folder makes
// them stale all the way up. A folder's timestamp is its own modification
// time, which its children don't determine, so a stated one is kept; a
// null one is filled from the newest child, as c4m.PropagateMetadata (and
// so a scan) fills it. Nil entries (the root) are skipped.
func rederiveDirs(m *c4m.Manifest, dirs ...*c4m.Entry) {
	stale := make(map[*c4m.Entry]bool)
	for _, d := range dirs {
		if d == nil {
			continue
		}
		stale[d] = true
		for _, a := range m.Ancestors(d) {
			stale[a] = true
		}
	}
	// Walk order puts every folder before its descendants, so walking it
	// backwards derives each folder after the folders below it.
	for i := len(m.Entries) - 1; i >= 0; i-- {
		d := m.Entries[i]
		if !stale[d] {
			continue
		}
		d.Size, d.Timestamp, d.C4ID = deriveDir(d, m.Children(d))
	}
}

// deriveDir returns the size, timestamp and C4 ID that dir's listed
// children give it, by the library's rules. The size and a null timestamp
// are what c4m.PropagateMetadata computes for the folder over its direct
// children; a size is null if any child's is. The C4 ID is the C4 ID of
// the children's canonical one-level listing, as Manifest.WriteCanonical
// writes it. No children is an empty folder: size 0, the timestamp as
// stated, and the C4 ID of the empty listing. The children are not
// modified.
func deriveDir(dir *c4m.Entry, children []*c4m.Entry) (int64, time.Time, c4.ID) {
	listing := c4m.NewManifest()
	scope := []*c4m.Entry{{Name: dir.Name, Depth: 0, Mode: dir.Mode, Size: -1, Timestamp: dir.Timestamp}}
	nullChildSize := false
	for _, c := range children {
		at0, at1 := *c, *c
		at0.Depth, at1.Depth = 0, 1
		listing.AddEntry(&at0)
		scope = append(scope, &at1)
		if c.Size < 0 {
			nullChildSize = true
		}
	}
	// The folder's C4 ID is its listing's, and it is stated before the
	// propagation: from core 1.0.27 PropagateMetadata gives a childless
	// folder size 0 only when its ID is the empty listing's, and here the
	// children are known (the folder holds exactly these), so an empty
	// folder is one this c4m states.
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(listing.WriteCanonical(pw)) }()
	id := c4.Identify(pr)
	scope[0].C4ID = id
	c4m.PropagateMetadata(scope)
	size := scope[0].Size
	if nullChildSize {
		size = -1 // a child's size is unknown, so the folder's is
	}
	return size, scope[0].Timestamp, id
}

// storeRoot returns the filesystem root of a store, if it has one.
// Returns "" for S3 or other non-filesystem stores.
func storeRoot(s c4store.Store) string {
	type rooter interface{ Root() string }
	if r, ok := s.(rooter); ok {
		return r.Root()
	}
	return ""
}

// osExit is the function used to exit the process. It can be replaced
// in tests to prevent actual exits.
var osExit = os.Exit

// die prints an error and exits.
func die(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, "c4sh: "+format+"\n", args...)
	osExit(1)
}
