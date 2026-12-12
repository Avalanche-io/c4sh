package main

import (
	"crypto/sha512"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Avalanche-io/c4"
	"github.com/Avalanche-io/c4/c4m"
	"github.com/Avalanche-io/c4/reconcile"
	"github.com/Avalanche-io/c4/scan"
	c4store "github.com/Avalanche-io/c4/store"
	"github.com/Avalanche-io/c4sh/internal/ctx"
)

// runCp implements "c4sh cp" — the universal verb for moving content across
// the boundary between real filesystems and c4m files.
//
// Three modes based on source/destination types:
//
//	cp ./project/ project.c4m:       → real → c4m  (capture)
//	cp project.c4m:shots/ ./out/     → c4m → real  (extract)
//	cp project.c4m:shots/ out.c4m:   → c4m → c4m   (instant)
func runCp(args []string) {
	// Strip flags (c4m operations are always recursive; other flags silently ignored)
	var filtered []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") && !strings.Contains(a, ".c4m") && !strings.Contains(a, ":") {
			continue
		}
		filtered = append(filtered, a)
	}

	if len(filtered) < 2 {
		fmt.Fprintf(os.Stderr, "Usage: c4sh cp <source> <dest...>\n")
		osExit(1)
	}

	// When inside a c4m context, resolve bare relative paths as c4m references.
	cur := ctx.Current()
	if cur != nil {
		for i := range filtered {
			filtered[i] = resolveInContext(filtered[i], cur)
		}
	}

	// Multi-destination: 3+ args means first is source, rest are destinations.
	if len(filtered) >= 3 {
		src := filtered[0]
		dests := filtered[1:]
		cpMultiDest(src, dests)
		return
	}

	src := filtered[0]
	dst := filtered[1]

	srcIsC4m := isC4mPath(src)
	dstIsC4m := isC4mPath(dst)

	// If neither side is a c4m path, fall through to system cp
	if !srcIsC4m && !dstIsC4m {
		fallthrough_("cp", args)
		return
	}

	switch {
	case !srcIsC4m && dstIsC4m:
		cpRealToC4m(src, dst)
	case srcIsC4m && !dstIsC4m:
		cpC4mToReal(src, dst)
	case srcIsC4m && dstIsC4m:
		cpC4mToC4m(src, dst)
	}
}

// cpRealToC4m captures a real directory or file into a c4m file.
// Content goes to the store, structure goes to the c4m.
//
// Uses scan.Dir to produce the manifest, then stores content separately.
func cpRealToC4m(src, dst string) {
	src = expandHome(src)
	dstC4m, dstSub := splitC4mPath(dst)

	info, err := os.Stat(src)
	if err != nil {
		die("cp: %v", err)
	}

	store, err := openStore()
	if err != nil {
		die("cp: store: %v", err)
	}

	// Load the destination c4m, or create it only if it does not exist.
	m, err := loadDestination(dstC4m)
	if err != nil {
		die("cp: %v", err)
	}

	if !info.IsDir() {
		// Single file capture
		id, err := storeFile(store, src)
		if err != nil {
			die("cp: %v", err)
		}
		name := filepath.Base(src)
		entry := &c4m.Entry{
			Name:      name,
			Depth:     0,
			Mode:      info.Mode(),
			Size:      info.Size(),
			Timestamp: info.ModTime().UTC(),
			C4ID:      id,
		}
		if err := graftEntries(m, dstSub, nil, []*c4m.Entry{entry}); err != nil {
			die("cp: %v", err)
		}
	} else {
		// Directory capture — scan to produce manifest, then store content.
		scanned, err := scan.Dir(src, scan.WithMode(scan.ModeFull))
		if err != nil {
			die("cp: scan: %v", err)
		}

		// Every entry is kept exactly as the scan describes it, links
		// included, so the capture is what c4 id gives for the same tree
		// and every folder's size and C4 ID counts exactly the entries the
		// c4m lists. Through 1.0.26 links were dropped here while their
		// folders kept the aggregates that counted them, so the c4m
		// described no tree that exists. The scanned manifest is in walk
		// order, so the entries are a block to graft.
		var block []*c4m.Entry
		for _, e := range scanned.Entries {
			cp := *e // shallow copy
			block = append(block, &cp)
			if e.IsDir() || e.C4ID.IsNil() {
				continue
			}
			// Content goes to the store as c4 id -s stores it: the bytes
			// the path opens to, which for a link to a file are its
			// target's. A link to a folder opens to no content.
			relPath := scanned.EntryPath(e)
			absPath := filepath.Join(src, filepath.FromSlash(relPath))
			if fi, sErr := os.Stat(absPath); sErr != nil || !fi.Mode().IsRegular() {
				continue
			}
			if _, sErr := storeFile(store, absPath); sErr != nil {
				fmt.Fprintf(os.Stderr, "c4sh: cp: %s: %v\n", relPath, sErr)
			}
		}
		// A folder the copy creates for the source takes the source's
		// observed mode and time.
		srcDir := &c4m.Entry{Name: info.Name() + "/", Mode: info.Mode(), Timestamp: info.ModTime().UTC()}
		if err := graftEntries(m, dstSub, srcDir, block); err != nil {
			die("cp: %v", err)
		}
	}

	if err := saveManifest(dstC4m, m); err != nil {
		die("cp: %v", err)
	}
}

// cpC4mToReal extracts content from a c4m file to the real filesystem.
//
// For full-manifest and subtree extractions, uses the reconcile package
// to plan and apply filesystem operations. This gets correct timestamp
// truncation, deepest-first directory timestamps, and symlink safety.
func cpC4mToReal(src, dst string) {
	dst = expandHome(dst)
	srcC4m, srcSub := splitC4mPath(src)

	m, err := loadManifest(srcC4m)
	if err != nil {
		die("cp: %v", err)
	}

	store, err := openStore()
	if err != nil {
		die("cp: store: %v", err)
	}

	// What the source names decides the kind of copy, never how many
	// entries it holds: a folder with one file is still a folder.
	target := subtreeRoot(m, srcSub)
	if srcSub != "" && target == nil {
		die("cp: %s: not found in %s", srcSub, srcC4m)
	}

	// A single file: write just that.
	if target != nil && !target.IsDir() {
		dstPath := dst
		if di, err := os.Stat(dst); err == nil && di.IsDir() {
			dstPath = filepath.Join(dst, target.Name)
		}
		err := doExtractEntry(store, target, dstPath)
		if errors.As(err, new(unknownContent)) {
			fmt.Fprintf(os.Stderr, "c4sh: cp: %v\n", err)
			return
		}
		if err != nil {
			die("cp: %v", err)
		}
		return
	}

	// A folder (or the whole c4m): write its contents into dst.
	entries := entriesForSubtree(m, srcSub)
	if len(entries) == 0 {
		if err := os.MkdirAll(dst, 0755); err != nil {
			die("cp: %v", err)
		}
		return
	}

	// Build a sub-manifest from the resolved entries for reconcile.
	subM := cpSubManifest(m, entries)

	// Use reconcile to materialize the manifest to the directory.
	// The store implements reconcile.ContentSource (Has + Open); kept
	// serves bytes from files in dst that the plan would have moved.
	kept := keptFiles{}
	r := reconcile.New(reconcile.WithSource(store), reconcile.WithSource(kept))
	plan, err := r.Plan(subM, dst)
	if err != nil {
		die("cp: reconcile plan: %v", err)
	}
	removeNothing(plan, kept)
	if !plan.IsComplete() {
		// Report missing content but continue with what we have.
		for _, mid := range plan.Missing {
			fmt.Fprintf(os.Stderr, "c4sh: cp: missing content %s\n", mid)
		}
		die("cp: %d objects missing from store", len(plan.Missing))
	}

	result, err := r.Apply(plan, dst)
	if err != nil {
		die("cp: reconcile apply: %v", err)
	}
	for _, e := range result.Errors {
		fmt.Fprintf(os.Stderr, "c4sh: cp: %v\n", e)
	}
	// Any entry the reconciler couldn't write is a failed copy. Through
	// 1.0.26 cp printed the errors and still exited 0.
	if len(result.Errors) > 0 {
		osExit(1)
	}
}

// loadDestination loads the c4m cp writes into. Only a c4m that does not
// exist is created, empty. Any other error refuses, before anything is
// written: one that names a base (baseError), and one that exists but does
// not decode, whose error names the file and the line and field the
// decoder stopped at. Through 1.0.26 every error but a base's was dropped
// and the destination was written over with a c4m holding only what was
// copied in.
func loadDestination(path string) (*c4m.Manifest, error) {
	m, err := loadManifest(path)
	switch {
	case err == nil:
		return m, nil
	case errors.As(err, new(baseError)):
		return nil, err
	case errors.Is(err, fs.ErrNotExist):
		return c4m.NewManifest(), nil
	}
	return nil, fmt.Errorf("%s: %w; nothing was written", path, err)
}

// removeNothing makes reconcile's plan a copy. Reconcile plans to make dst
// equal to the c4m: it removes every file and folder in dst the c4m does
// not name, and where one of those files holds bytes a created file needs,
// it moves it to that name instead. cp writes what the source names and
// removes nothing, as cp -R does: a file the c4m names replaces the one of
// that name, and everything else in dst stays. So removals are dropped, and
// a move becomes a create that copies from where the file is (verified
// against its C4 ID as it is copied). A move only ever takes its bytes from
// a path the c4m does not name, so no create writes over a file another
// create copies from.
func removeNothing(plan *reconcile.Plan, kept keptFiles) {
	ops := plan.Operations[:0]
	for _, op := range plan.Operations {
		switch op.Type {
		case reconcile.OpRemove, reconcile.OpRmdir:
			continue
		case reconcile.OpMove:
			kept[op.ContentID] = op.SrcPath
			op.Type = reconcile.OpCreate
			op.SrcPath = ""
		}
		ops = append(ops, op)
	}
	plan.Operations = ops
}

// keptFiles is a content source over files in the destination that stay
// where they are: C4 ID to path. Every byte read from one is checked
// against the ID as it is written.
type keptFiles map[c4.ID]string

func (k keptFiles) Has(id c4.ID) bool {
	_, ok := k.ContentPath(id)
	return ok
}

func (k keptFiles) Open(id c4.ID) (io.ReadCloser, error) {
	p, ok := k.ContentPath(id)
	if !ok {
		return nil, os.ErrNotExist
	}
	return os.Open(p)
}

func (k keptFiles) ContentPath(id c4.ID) (string, bool) {
	p, ok := k[id]
	if !ok {
		return "", false
	}
	if info, err := os.Stat(p); err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	return p, true
}

// cpC4mToC4m copies entries between c4m files. No content I/O — just
// manifest text manipulation. Content IDs stay the same.
func cpC4mToC4m(src, dst string) {
	srcC4m, srcSub := splitC4mPath(src)
	dstC4m, dstSub := splitC4mPath(dst)

	srcM, err := loadManifest(srcC4m)
	if err != nil {
		die("cp: %v", err)
	}

	// Load or create destination manifest
	dstM := srcM
	sameFile := srcC4m == dstC4m
	if !sameFile {
		dstM, err = loadDestination(dstC4m)
		if err != nil {
			die("cp: %v", err)
		}
	}

	// A file is copied into dstSub; a folder (or the root) has its
	// contents copied, and a folder the copy creates for it takes the
	// source folder's mode and stated time.
	target := subtreeRoot(srcM, srcSub)
	if srcSub != "" && target == nil {
		die("cp: %s: not found in %s", srcSub, srcC4m)
	}
	var block []*c4m.Entry
	var srcDir *c4m.Entry
	if target != nil && !target.IsDir() {
		block = []*c4m.Entry{target}
	} else {
		srcDir = target
		for _, re := range entriesForSubtree(srcM, srcSub) {
			cp := *re.entry
			cp.Depth = re.depthOffset
			block = append(block, &cp)
		}
	}

	if err := graftEntries(dstM, dstSub, srcDir, block); err != nil {
		die("cp: %v", err)
	}
	keepRangeLists(dstM, srcM, block)
	if err := saveManifest(dstC4m, dstM); err != nil {
		die("cp: %v", err)
	}
}

// cpSubManifest builds the manifest cp hands to reconcile for the resolved
// entries: each at its depth below the copied folder, with the ID list of
// every folded range among them, so a range whose list is only inline in
// the source c4m still names its frames.
func cpSubManifest(m *c4m.Manifest, entries []resolvedEntry) *c4m.Manifest {
	subM := c4m.NewManifest()
	var copied []*c4m.Entry
	for _, re := range entries {
		cp := *re.entry
		cp.Depth = re.depthOffset
		subM.AddEntry(&cp)
		copied = append(copied, &cp)
	}
	subM.SortEntries()
	keepRangeLists(subM, m, copied)
	return subM
}

// keepRangeLists copies into dst the inline ID list src holds for each
// folded range among entries. A range's list names its frames as a
// listing names a folder's children; a copy that drops it drops the
// frames' C4 IDs.
func keepRangeLists(dst, src *c4m.Manifest, entries []*c4m.Entry) {
	for _, e := range entries {
		if !e.IsSequence {
			continue
		}
		list, ok := src.RangeData[e.C4ID]
		if !ok {
			continue
		}
		if dst.RangeData == nil {
			dst.RangeData = make(map[c4.ID]string)
		}
		dst.RangeData[e.C4ID] = list
	}
}

// cpMultiDest copies a real source directory to multiple destinations
// simultaneously using reconcile.Distribute. Each source file is read
// once and fanned out to all targets in a single pass.
func cpMultiDest(src string, dests []string) {
	src = expandHome(src)
	info, err := os.Stat(src)
	if err != nil {
		die("cp: %v", err)
	}
	if !info.IsDir() {
		die("cp: multi-dest requires a directory source")
	}

	// Classify destinations and build reconcile targets.
	type c4mDest struct {
		c4mFile string
	}
	var targets []reconcile.Target
	var c4mDests []c4mDest // parallel to targets, only for c4m entries

	for _, d := range dests {
		if !isC4mPath(d) {
			targets = append(targets, reconcile.ToDir(expandHome(d)))
			c4mDests = append(c4mDests, c4mDest{})
			continue
		}
		c4mFile, _ := splitC4mPath(d)
		store, sErr := openStore()
		if sErr != nil {
			die("cp: store: %v", sErr)
		}
		targets = append(targets, reconcile.ToStore(store))
		c4mDests = append(c4mDests, c4mDest{c4mFile: c4mFile})
	}

	result, err := reconcile.Distribute(src, targets...)
	if err != nil {
		die("cp: %v", err)
	}

	// Report per-target errors. Any of them makes the copy a failure,
	// reported once every destination has been written (through 1.0.26
	// cp printed them and still exited 0).
	failed := false
	for _, tr := range result.Targets {
		for _, e := range tr.Errors {
			fmt.Fprintf(os.Stderr, "c4sh: cp: %s: %v\n", tr.Target, e)
			failed = true
		}
	}

	// Distribute's manifest leaves folder C4 IDs null. Each folder's size,
	// time and C4 ID are derived from its listed children through the
	// library, deepest first, before any c4m is saved.
	if result.Manifest != nil {
		var dirs []*c4m.Entry
		for _, e := range result.Manifest.Entries {
			if e.IsDir() {
				dirs = append(dirs, e)
			}
		}
		rederiveDirs(result.Manifest, dirs...)
	}

	// Save manifest for each c4m destination.
	for i, cd := range c4mDests {
		if cd.c4mFile == "" {
			continue
		}
		_, sub := splitC4mPath(dests[i])

		// If the c4m destination has a subpath, wrap the manifest entries.
		m := result.Manifest
		if sub != "" {
			srcDir := &c4m.Entry{Name: info.Name() + "/", Mode: info.Mode(), Timestamp: info.ModTime().UTC()}
			wrapped, wErr := wrapManifestInSubpath(m, sub, srcDir)
			if wErr != nil {
				fmt.Fprintf(os.Stderr, "c4sh: cp: %v\n", wErr)
				failed = true
				continue
			}
			m = wrapped
		}

		if sErr := saveManifest(cd.c4mFile, m); sErr != nil {
			fmt.Fprintf(os.Stderr, "c4sh: cp: %v\n", sErr)
			failed = true
		}
	}
	if failed {
		osExit(1)
	}
}

// wrapManifestInSubpath returns a new manifest holding m's entries under
// the folder sub, created as graftEntries creates it (the last folder
// takes srcDir's mode and time).
func wrapManifestInSubpath(m *c4m.Manifest, sub string, srcDir *c4m.Entry) (*c4m.Manifest, error) {
	wrapped := c4m.NewManifest()
	if err := graftEntries(wrapped, sub, srcDir, m.Entries); err != nil {
		return nil, err
	}
	return wrapped, nil
}

// graftEntries copies block (entries in walk order) into m under the folder
// dstSub, "" for the root, as cp -R would:
//   - The block's top level goes in directly under dstSub, whatever depth it
//     had where it came from: a file copied out of a/b/c/ is a child of
//     dstSub, not of a folder three levels below it.
//   - Missing folders on the way to dstSub are created. The last one is the
//     source folder's copy and takes srcDir's mode and stated time; the
//     others, and the last one when srcDir is nil, have no source, so their
//     time is null (never the clock) and their mode the default.
//   - An entry whose name is free is placed under its new parent; a file
//     replaces a file of the same name; a folder merges into a folder of the
//     same name, which keeps its own line.
//   - Every folder whose listing changed, and the folders above it, are
//     re-derived through the library (rederiveDirs).
//
// The block is copied first, so it may come from m itself.
func graftEntries(m *c4m.Manifest, dstSub string, srcDir *c4m.Entry, block []*c4m.Entry) error {
	// The copies are rebased so the block's top level is at depth 0.
	// Through 1.0.26 a file copied into a c4m kept the right depth but went
	// at the c4m's end, so it read back under the last folder; after
	// placement was fixed it kept its source depth instead, so it read back
	// in another folder, or replaced a file there.
	copies := make([]*c4m.Entry, len(block))
	for i, e := range block {
		cp := *e
		cp.Depth -= block[0].Depth
		copies[i] = &cp
	}
	parent, err := ensureDirPath(m, dstSub, srcDir)
	if err != nil {
		return err
	}
	// Into an empty folder (or an empty c4m) nothing can collide, so the
	// block goes in whole.
	empty := len(m.Entries) == 0
	if parent != nil {
		empty = len(m.Children(parent)) == 0
	}
	if empty {
		base := 0
		if parent != nil {
			base = parent.Depth + 1
		}
		for _, e := range copies {
			e.Depth += base
		}
		placeSubtree(m, parent, copies)
		rederiveDirs(m, parent)
		return nil
	}
	touched := []*c4m.Entry{parent}
	for _, sub := range splitTopLevel(copies) {
		t, err := mergeSubtree(m, parent, sub)
		if err != nil {
			return err
		}
		touched = append(touched, t...)
	}
	rederiveDirs(m, touched...)
	return nil
}

// ensureDirPath returns the folder dstSub names in m, creating any part of
// the path that is missing, as graftEntries describes. "" is the root (nil).
func ensureDirPath(m *c4m.Manifest, dstSub string, srcDir *c4m.Entry) (*c4m.Entry, error) {
	dstSub = strings.Trim(dstSub, "/")
	if dstSub == "" {
		return nil, nil
	}
	parts := strings.Split(dstSub, "/")
	var parent *c4m.Entry
	for i, part := range parts {
		if e := childNamed(m, parent, part+"/"); e != nil {
			parent = e
			continue
		}
		if childNamed(m, parent, part) != nil {
			return nil, fmt.Errorf("%s: not a directory", strings.Join(parts[:i+1], "/"))
		}
		e := &c4m.Entry{Name: part + "/", Mode: os.ModeDir | 0755, Timestamp: c4m.NullTimestamp()}
		if parent != nil {
			e.Depth = parent.Depth + 1
		}
		if i == len(parts)-1 && srcDir != nil {
			e.Mode, e.Timestamp = srcDir.Mode, srcDir.Timestamp
		}
		e.Size, _, e.C4ID = deriveDir(e, nil)
		placeSubtree(m, parent, []*c4m.Entry{e})
		parent = e
	}
	return parent, nil
}

// mergeSubtree puts sub (an entry and its descendants, top at depth 0)
// under parent, as graftEntries describes, and returns the folders whose
// listings changed.
func mergeSubtree(m *c4m.Manifest, parent *c4m.Entry, sub []*c4m.Entry) ([]*c4m.Entry, error) {
	top := sub[0]
	other := strings.TrimSuffix(top.Name, "/")
	if !top.IsDir() {
		other += "/"
	}
	if e := childNamed(m, parent, other); e != nil {
		return nil, fmt.Errorf("%s: cannot overwrite a %s with a %s", strings.TrimSuffix(m.EntryPath(e), "/"), kind(e), kind(top))
	}

	existing := childNamed(m, parent, top.Name)
	if existing != nil && existing.IsDir() {
		touched := []*c4m.Entry{existing}
		rest := sub[1:]
		for _, e := range rest {
			e.Depth--
		}
		for _, child := range splitTopLevel(rest) {
			t, err := mergeSubtree(m, existing, child)
			if err != nil {
				return nil, err
			}
			touched = append(touched, t...)
		}
		return touched, nil
	}
	if existing != nil {
		takeSubtree(m, existing)
	}
	base := 0
	if parent != nil {
		base = parent.Depth + 1
	}
	for _, e := range sub {
		e.Depth += base
	}
	placeSubtree(m, parent, sub)
	return []*c4m.Entry{parent}, nil
}

// splitTopLevel splits a block in walk order into its top-level subtrees.
func splitTopLevel(block []*c4m.Entry) [][]*c4m.Entry {
	var subs [][]*c4m.Entry
	for i, e := range block {
		if e.Depth == 0 || i == 0 {
			subs = append(subs, []*c4m.Entry{e})
			continue
		}
		subs[len(subs)-1] = append(subs[len(subs)-1], e)
	}
	return subs
}

// childNamed returns parent's child (a root entry when parent is nil)
// whose name is exactly name, or nil.
func childNamed(m *c4m.Manifest, parent *c4m.Entry, name string) *c4m.Entry {
	kids := m.Root()
	if parent != nil {
		kids = m.Children(parent)
	}
	for _, e := range kids {
		if e.Name == name {
			return e
		}
	}
	return nil
}

func kind(e *c4m.Entry) string {
	if e.IsDir() {
		return "folder"
	}
	return "file"
}

// --------------------------------------------------------------------------
// Helpers
// --------------------------------------------------------------------------

// resolvedEntry holds an entry with its reconstructed relative path
// (relative to the subtree root being operated on) and depth offset.
type resolvedEntry struct {
	entry       *c4m.Entry
	relPath     string // path relative to subtree root
	depthOffset int    // depth relative to subtree root
}

// entriesForSubtree returns entries under a given subpath, with relative
// paths and depth offsets computed from the subtree root.
// If srcSub is empty, returns all entries at depth 0+.
// If srcSub points to a file, returns just that file.
// If srcSub points to a directory, returns the directory and all descendants.
func entriesForSubtree(m *c4m.Manifest, srcSub string) []resolvedEntry {
	if srcSub == "" {
		// All entries — return everything
		var result []resolvedEntry
		for _, e := range m.Entries {
			result = append(result, resolvedEntry{
				entry:       e,
				relPath:     entryFullPath(m, e),
				depthOffset: e.Depth,
			})
		}
		return result
	}

	target := subtreeRoot(m, srcSub)
	if target == nil {
		return nil
	}

	// Single file — return just this entry
	if !target.IsDir() {
		return []resolvedEntry{{
			entry:       target,
			relPath:     target.Name,
			depthOffset: 0,
		}}
	}

	// Directory — collect all descendants (not the directory itself)
	// so that "cp project.c4m:shots/ out.c4m:" copies shots' contents
	targetPath := strings.TrimSuffix(m.EntryPath(target), "/")
	baseDepth := target.Depth
	var result []resolvedEntry
	for _, e := range m.Descendants(target) {
		depthOff := e.Depth - baseDepth - 1
		full := entryFullPath(m, e)
		rel := strings.TrimPrefix(full, targetPath+"/")
		result = append(result, resolvedEntry{
			entry:       e,
			relPath:     rel,
			depthOffset: depthOff,
		})
	}
	return result
}

// subtreeRoot returns the entry srcSub names (a folder with or without its
// trailing slash), or nil for the c4m root or a name that isn't there.
func subtreeRoot(m *c4m.Manifest, srcSub string) *c4m.Entry {
	if srcSub == "" {
		return nil
	}
	if e := m.GetEntry(srcSub); e != nil {
		return e
	}
	return m.GetEntry(srcSub + "/")
}

// storeFile reads a file, stores its content, and returns the C4 ID.
func storeFile(store interface{ Put(io.Reader) (c4.ID, error) }, path string) (c4.ID, error) {
	f, err := os.Open(path)
	if err != nil {
		return c4.ID{}, err
	}
	defer f.Close()
	return store.Put(f)
}

// doExtractEntry extracts a single file entry from the store to disk,
// following core's reconcile, which writes every other extract.
//
// A null C4 ID is content the c4m doesn't know, and reconcile plans
// nothing for it ("cannot create without a C4 ID", reconcile/plan.go): an
// existing file is left exactly as it is and none is created. That is
// reported as unknownContent, which is not a failure. Through 1.0.26 an
// existing file was truncated to 0 bytes and a missing one created empty.
//
// Otherwise the bytes are written beside dstPath by core's DurableWriter,
// hashed as they pass, and published (synced, then renamed over dstPath)
// only when they are the entry's C4 ID. Bytes from the store that are not
// (other bytes, or too few) leave dstPath as it was, and the error names
// the object. Through 1.0.26 dstPath was truncated first and whatever the
// store returned was written into it.
func doExtractEntry(store interface {
	Open(c4.ID) (io.ReadCloser, error)
}, e *c4m.Entry, dstPath string) error {
	if e.C4ID.IsNil() {
		_, err := os.Lstat(dstPath)
		return unknownContent{path: dstPath, exists: err == nil}
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0755); err != nil {
		return err
	}

	rc, err := store.Open(e.C4ID)
	if err != nil {
		return fmt.Errorf("content not found for %s (%s)", e.Name, e.C4ID)
	}
	defer rc.Close()

	// A null mode never overwrites: an existing file keeps its own. A file
	// it creates takes the platform default, as os.Create would give it.
	var keepMode os.FileMode
	if info, err := os.Stat(dstPath); err == nil && e.Mode.Perm() == 0 {
		keepMode = info.Mode().Perm()
	} else if e.Mode.Perm() == 0 {
		keepMode = defaultFileMode
	}

	dw, err := c4store.NewDurableWriter(dstPath)
	if err != nil {
		return err
	}
	h := sha512.New()
	if _, err := io.Copy(dw, io.TeeReader(rc, h)); err != nil {
		dw.Abort()
		return fmt.Errorf("write %s: %v; it was left as it was", dstPath, err)
	}
	var got c4.ID
	copy(got[:], h.Sum(nil))
	if got != e.C4ID {
		dw.Abort()
		return fmt.Errorf("the store's object %s does not hold those bytes (it read as %s); %s was left as it was", e.C4ID, got, dstPath)
	}
	if err := dw.Close(); err != nil {
		return fmt.Errorf("write %s: %v", dstPath, err)
	}
	if keepMode != 0 {
		os.Chmod(dstPath, keepMode)
	}
	setFileMetadata(dstPath, e)
	return nil
}

// unknownContent is an entry with a null C4 ID that cp leaves alone: its
// content is unknown in the c4m, so an existing file is not changed and a
// missing one is not created. It is reported, and is not a failure.
type unknownContent struct {
	path   string
	exists bool
}

func (u unknownContent) Error() string {
	if u.exists {
		return fmt.Sprintf("%s: its content is unknown in the c4m (null C4 ID), so it is left as it is", u.path)
	}
	return fmt.Sprintf("%s: its content is unknown in the c4m (null C4 ID), so it is not created", u.path)
}

// setFileMetadata applies mode and timestamp from a c4m entry to a real file.
func setFileMetadata(path string, e *c4m.Entry) {
	mode := e.Mode.Perm()
	if mode != 0 {
		os.Chmod(path, mode)
	}
	if !e.Timestamp.Equal(c4m.NullTimestamp()) {
		os.Chtimes(path, e.Timestamp, e.Timestamp)
	}
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, p[2:])
	}
	return p
}
