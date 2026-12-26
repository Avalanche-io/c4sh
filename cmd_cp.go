package main

import (
	"crypto/sha512"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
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
//
// Onto files that already exist it behaves as cp -R: it writes what the
// source names and never removes what the source doesn't name, and a file
// it writes over has its bytes kept in the store first (see keepLost).
func runCp(args []string) {
	flags, filtered := splitCpArgs(args)

	if len(filtered) < 2 {
		fmt.Fprintf(os.Stderr, "Usage: c4sh cp [-rRfPpaX] <source> <dest...>\n")
		osExit(1)
	}

	// When inside a c4m context, resolve bare relative paths as c4m references.
	cur := ctx.Current()
	if cur != nil {
		for i := range filtered {
			typed := filtered[i]
			filtered[i] = resolveInContext(typed, cur)
			// A trailing slash is kept: it decides whether a folder or its
			// contents is copied (cp_folder_rule.go), and resolving cleans it
			// away; without it `cp shots/ X.c4m:shots/` inside a c4m would
			// copy the folder itself, and a second run would make shots/shots/.
			if strings.HasSuffix(typed, "/") && !strings.HasSuffix(filtered[i], "/") && !strings.HasSuffix(filtered[i], ":") {
				filtered[i] += "/"
			}
		}
	}

	// Multi-destination: 3+ args means first is source, rest are destinations.
	if len(filtered) >= 3 {
		refuseCpFlags(flags)
		src := filtered[0]
		dests := filtered[1:]
		cpMultiDest(src, dests)
		return
	}

	src := filtered[0]
	dst := filtered[1]

	srcIsC4m := isC4mPath(src)
	dstIsC4m := isC4mPath(dst)

	// If neither side is a c4m path, fall through to system cp, with every
	// argument as typed.
	if !srcIsC4m && !dstIsC4m {
		fallthrough_("cp", args)
		return
	}

	refuseCpFlags(flags)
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
	spelled := src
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
		// A file the scan couldn't read is refused before anything is
		// stored or written, as c4 patch SRC/ DEST/ refuses it: the c4m
		// would describe a tree it doesn't hold. Through 1.0.26 the file
		// was dropped and its folder kept the values that counted it, exit
		// 0; on the 1.0.27 line before this it was written as a null
		// entry, exit 0, silently.
		refuseUntaken(src, dstC4m+" is untouched", untakenFiles(scanned), "couldn't be read")

		// Every entry is kept exactly as the scan describes it, links
		// included, so the capture is what c4 id gives for the same tree
		// and every folder's size and C4 ID counts exactly the entries the
		// c4m lists. Through 1.0.26 links were dropped here while their
		// folders kept the aggregates that counted them, so the c4m
		// described no tree that exists. The scanned manifest is in walk
		// order, so the entries are a block to graft.
		var block []*c4m.Entry
		var unstored []string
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
			fi, sErr := os.Stat(absPath)
			if sErr == nil && !fi.Mode().IsRegular() {
				continue
			}
			if sErr == nil {
				_, sErr = storeFile(store, absPath)
			}
			if sErr != nil {
				fmt.Fprintf(os.Stderr, "c4sh: cp: %s: %v\n", relPath, sErr)
				unstored = append(unstored, relPath)
			}
		}
		// A file that couldn't be stored as scanned (gone, changed or
		// unreadable since the scan) leaves the c4m unwritten, after the
		// pass has stored what it could: the c4m would name content the
		// store lacks. Through 1.0.26 the c4m was saved, exit 0.
		sort.Strings(unstored)
		refuseUntaken(src, dstC4m+" is untouched", unstored, "couldn't be stored as scanned")
		// A folder the copy creates for the source takes the source's
		// observed mode and time.
		srcDir := &c4m.Entry{Name: info.Name() + "/", Mode: info.Mode(), Timestamp: info.ModTime().UTC()}
		// Named without a trailing slash, into a folder that exists, the
		// source lands under its own name (cp_folder_rule.go).
		if err := new(lister).openTo(m, dstSub); err != nil {
			die("cp: %v; %s is untouched", err, dstC4m)
		}
		if folderAsItself(spelled) && c4mFolderExists(dstC4m, m, dstSub) {
			dstSub = underItsName(dstSub, info.Name())
		}
		if err := graftEntries(m, dstSub, srcDir, block); err != nil {
			die("cp: %v", err)
		}
	}

	if err := saveManifest(dstC4m, m); err != nil {
		die("cp: %v", err)
	}
}

// untakenFiles lists, sorted, the files a full scan recorded with a null
// C4 ID: ones it couldn't read. The rule is c4 id's (cmd/c4 untakenFiles):
// a folder, a folded sequence and a link carry no content of their own.
func untakenFiles(m *c4m.Manifest) []string {
	var paths []string
	for path, e := range c4m.EntryPaths(m.Entries) {
		if e.IsDir() || e.IsSequence || e.Target != "" || !e.C4ID.IsNil() {
			continue
		}
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

// refuseUntaken refuses a copy from src, with exit 2, when files under it
// couldn't be taken, naming them (the first five, then how many more) and
// saying what was left untouched. It returns when paths is empty. The
// wording is c4 patch SRC/ DEST/'s.
func refuseUntaken(src, untouched string, paths []string, why string) {
	if len(paths) == 0 {
		return
	}
	const shown = 5
	list := strings.Join(paths, ", ")
	if len(paths) > shown {
		list = fmt.Sprintf("%s, and %d more", strings.Join(paths[:shown], ", "), len(paths)-shown)
	}
	noun, one := "files", "file"
	for _, p := range paths {
		if strings.HasSuffix(p, "/") {
			noun, one = "entries", "entry"
			break
		}
	}
	if len(paths) == 1 {
		noun = one
	}
	fmt.Fprintf(os.Stderr, "c4sh: cp: %s: %d %s %s: %s; %s\n", withSlash(src), len(paths), noun, why, list, untouched)
	osExit(2)
}

// unreadableUnder lists, sorted, what under root can't be read: each
// regular file that won't open, and each folder that won't list (ending in
// a slash). Opening reads nothing. Links and other entries that aren't
// regular files are not opened.
func unreadableUnder(root string) []string {
	var bad []string
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		rel, rErr := filepath.Rel(root, path)
		if rErr != nil {
			rel = path
		}
		rel = filepath.ToSlash(rel)
		if err != nil {
			if d != nil && d.IsDir() {
				bad = append(bad, rel+"/")
			} else {
				bad = append(bad, rel)
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		f, oErr := os.Open(path)
		if oErr != nil {
			bad = append(bad, rel)
			return nil
		}
		f.Close()
		return nil
	})
	sort.Strings(bad)
	return bad
}

// withSlash gives a folder path ending in exactly one slash.
func withSlash(p string) string {
	return strings.TrimRight(p, "/") + "/"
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

	// The store is where content comes from and where the bytes of a file
	// written over are kept. None configured is not yet an error: what
	// would be written over is named first.
	store, err := c4store.OpenStore()
	if err != nil {
		die("cp: store: %v", err)
	}

	// What the source names decides the kind of copy, never how many
	// entries it holds: a folder with one file is still a folder.
	l := new(lister)
	if err := l.openTo(m, srcSub); err != nil {
		die("cp: %v; nothing was written", err)
	}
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
		if !target.C4ID.IsNil() {
			keepLost(store, lostBytes([]string{dstPath}, idSet(target.C4ID)))
		}
		if store == nil {
			dieNoStore()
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

	// A folder (or the whole c4m): write its contents into dst; or, named
	// without a trailing slash into a folder that exists, the folder itself
	// (cp_folder_rule.go).
	// Every folder it holds is made, so every listing is needed.
	if _, missing := l.openUnder(m, target); len(missing) > 0 {
		dieNotHere("cp", missing, fmt.Sprintf("%s is not complete here: %s not local. Nothing was written.", srcC4m, countOf(len(missing), "folder listing")))
	}
	entries := entriesForSubtree(m, srcSub)
	if di, err := os.Stat(dst); err == nil && di.IsDir() && target != nil && folderAsItself(srcSub) {
		entries = folderWithContents(m, target)
	}
	if len(entries) == 0 {
		if store == nil {
			dieNoStore()
		}
		if err := os.MkdirAll(dst, 0755); err != nil {
			die("cp: %v", err)
		}
		return
	}

	// Build a sub-manifest from the resolved entries for reconcile.
	subM := cpSubManifest(m, entries)

	// A kind change (a file in dst where the c4m has a folder of that name,
	// or a folder where it has a file) is refused before anything is
	// written, as cp -R refuses it: replacing the one with the other would
	// remove the user's file or folder.
	refuseKindChanges(subM, dst)

	// Use reconcile to materialize the manifest to the directory. Content
	// comes from dst itself first, then the store, as c4 patch reads it:
	// the planner counts a file dst already holds as available, so dst
	// must be a source too. Through 1.0.26 only the store was, and a copy
	// of a file dst held to a new name failed at apply ("file does not
	// exist"). A file the scan can't read is recorded with a null C4 ID
	// and serves nothing.
	opts := []reconcile.Option{}
	if di, err := os.Stat(dst); err == nil && di.IsDir() {
		current, err := scan.Dir(dst, scan.WithMode(scan.ModeFull))
		if err != nil {
			die("cp: %s: %v; nothing was written", dst, err)
		}
		opts = append(opts, reconcile.WithSource(reconcile.NewDirSource(current, dst)))
	}
	// With no store configured, the files the copy would write over are
	// named first, from a plan that takes every content as available and
	// is never applied; then the copy is refused for want of the store.
	if store == nil {
		dry := reconcile.New(append(opts, reconcile.WithDryRun(true), reconcile.WithSource(anyContent{}))...)
		if plan, err := dry.Plan(subM, dst); err == nil && plan.IsComplete() {
			asCpR(plan)
			keepLost(nil, lostBytes(overwrittenBy(plan, dst), survivingIDs(subM, plan)))
		}
		dieNoStore()
	}
	// The store implements reconcile.ContentSource (Has + Open). It is
	// also where Apply finds the bytes of each file written over already
	// kept (keepLost, below), so Apply's own check that nothing is lost
	// passes.
	opts = append(opts, reconcile.WithSource(store), reconcile.WithStoreRemovals(store))
	r := reconcile.New(opts...)
	plan, err := r.Plan(subM, dst)
	if err != nil {
		die("cp: reconcile plan: %v", err)
	}
	if !plan.IsComplete() {
		missing, files := contentsNotHere(subM, plan.Missing)
		dieNotHere("cp", missing, fmt.Sprintf("%s is complete here, but the content of %s not local. Nothing was written.", srcC4m, countOf(files, "file")))
	}

	// cp -R: nothing the source doesn't name is removed or moved away, and
	// the bytes of every file written over are kept before anything is
	// written. Through 1.0.27 the folder was made equal to the c4m: every
	// file it doesn't name was removed, and nothing removed or written over
	// was kept, even with a store configured.
	asCpR(plan)
	keepLost(store, lostBytes(overwrittenBy(plan, dst), survivingIDs(subM, plan)))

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

// refuseKindChanges ends the run, rc 1, before anything is written, when dst
// holds a file (or link) where m has a folder of that name, or a folder where
// m has a file or link. Each such path is named, up to five.
func refuseKindChanges(m *c4m.Manifest, dst string) {
	var clash []string
	for _, e := range m.Entries {
		rel := strings.TrimSuffix(m.EntryPath(e), "/")
		fi, err := os.Lstat(filepath.Join(dst, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		switch {
		case e.IsDir() && !fi.IsDir():
			clash = append(clash, rel+": a file is there where the c4m has a folder")
		case !e.IsDir() && fi.IsDir():
			clash = append(clash, rel+": a folder is there where the c4m has a file")
		}
	}
	if len(clash) == 0 {
		return
	}
	more := ""
	if len(clash) > 5 {
		more = fmt.Sprintf(" (and %d more)", len(clash)-5)
		clash = clash[:5]
	}
	die("cp: %s: %s%s; cp doesn't replace a file with a folder or a folder with a file, so nothing was written", dst, strings.Join(clash, "; "), more)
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
	l := new(lister)
	for _, err := range []error{l.openTo(srcM, srcSub), l.openTo(dstM, dstSub)} {
		if err != nil {
			die("cp: %v; nothing was changed", err)
		}
	}
	target := subtreeRoot(srcM, srcSub)
	if srcSub != "" && target == nil {
		die("cp: %s: not found in %s", srcSub, srcC4m)
	}
	var block []*c4m.Entry
	var srcDir *c4m.Entry
	switch {
	case target != nil && !target.IsDir():
		block = []*c4m.Entry{target}
	case target != nil && folderAsItself(srcSub) && c4mFolderExists(dstC4m, dstM, dstSub):
		// Named without a trailing slash, into a folder that exists: the
		// folder itself, its line and everything under it (cp_folder_rule.go).
		for _, re := range folderWithContents(srcM, target) {
			cp := *re.entry
			cp.Depth = re.depthOffset
			block = append(block, &cp)
		}
	default:
		// Its contents are copied, so it is opened. A folder it holds, or
		// one copied as itself (above), keeps its line.
		if err := l.open(srcM, target); err != nil {
			die("cp: %v; nothing was changed", err)
		}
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
	spelled := src
	src = expandHome(src)
	info, err := os.Stat(src)
	if err != nil {
		die("cp: %v", err)
	}
	// Named without a trailing slash, the source lands under its own name
	// in each destination folder that exists (cp_folder_rule.go).
	if info.IsDir() && folderAsItself(spelled) {
		dests = append([]string(nil), dests...)
		for i, d := range dests {
			if !isC4mPath(d) {
				if di, err := os.Stat(expandHome(d)); err == nil && di.IsDir() {
					dests[i] = filepath.Join(d, info.Name())
				}
				continue
			}
			c4mFile, sub := splitC4mPath(d)
			m, err := loadDestination(c4mFile)
			if err == nil {
				err = new(lister).openTo(m, sub)
			}
			if err == nil && c4mFolderExists(c4mFile, m, sub) {
				dests[i] = c4mFile + ":" + underItsName(sub, info.Name())
			}
		}
	}
	if !info.IsDir() {
		// Files and folders with no c4m named are the system cp's job:
		// cp a b dir/ copies two files into a folder. Through 1.0.27 this
		// said "multi-dest requires a directory source".
		named := false
		for _, d := range dests {
			named = named || isC4mPath(d)
		}
		if !named {
			die("cp: no c4m is named; c4sh cp reads three or more arguments as one folder copied to several destinations. To copy files into a folder, use the system cp (command cp %s)", strings.Join(append([]string{src}, dests...), " "))
		}
		die("cp: multi-dest requires a directory source")
	}

	// Every file under the source must open and every folder must list
	// before any destination is touched: reconcile.Distribute skips what
	// it can't read without a word, so each destination would hold a tree
	// the source doesn't. Through 1.0.26 such a file or folder was left out
	// of every destination and of the c4m, exit 0, silently.
	refuseUntaken(src, "no destination was touched", unreadableUnder(src), "couldn't be read")

	// Each c4m destination is read now, before any destination is touched,
	// and the source is copied INTO it after the copy, as the single-
	// destination form copies it: X.c4m: means one thing however many
	// destinations there are. A fragment (a c4m naming a base) is refused
	// here, as loadDestination refuses it, and so is a copy that would put a
	// file where the c4m has a folder or the reverse (tried on the source's
	// structure first). Through 1.0.27 each c4m destination was replaced by
	// the source's description, rc 0: every entry only it held was gone.
	srcDir := &c4m.Entry{Name: info.Name() + "/", Mode: info.Mode(), Timestamp: info.ModTime().UTC()}
	into := make(map[string]*c4m.Manifest)
	var shape *c4m.Manifest
	for _, d := range dests {
		if !isC4mPath(d) {
			continue
		}
		c4mFile, sub := splitC4mPath(d)
		m, err := loadDestination(c4mFile)
		if err != nil {
			die("cp: %v; no destination was touched", err)
		}
		if shape == nil {
			if shape, err = scan.Dir(src, scan.WithMode(scan.ModeStructure)); err != nil {
				die("cp: scan: %v; no destination was touched", err)
			}
		}
		if err := graftEntries(m.Copy(), sub, srcDir, shape.Entries); err != nil {
			die("cp: %s: %v; no destination was touched", c4mFile, err)
		}
		into[d] = m
	}

	// A file a destination folder already holds where the source has a
	// file is written over; its bytes are kept in the store first, or no
	// destination is touched. Through 1.0.27 they were written over with
	// no copy kept.
	var folders []string
	for _, d := range dests {
		if !isC4mPath(d) {
			folders = append(folders, expandHome(d))
		}
	}
	lost := lostInFolders(src, folders)
	if len(lost) > 0 {
		store, err := c4store.OpenStore()
		if err != nil {
			die("cp: store: %v", err)
		}
		keepLost(store, lost)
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

	// Each kept file is cleared, so the copy writes a new file where it was
	// (Distribute writes over no file whose bytes would be lost). If the
	// copy then fails, each cleared path is named with the C4 ID its bytes
	// are kept under.
	clearKept(lost)
	result, err := reconcile.Distribute(src, targets...)
	if err != nil {
		nameCleared(lost)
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

	// Copy the source into each c4m destination and save it.
	for i, cd := range c4mDests {
		if cd.c4mFile == "" {
			continue
		}
		_, sub := splitC4mPath(dests[i])
		m := into[dests[i]]
		if gErr := graftEntries(m, sub, srcDir, result.Manifest.Entries); gErr != nil {
			fmt.Fprintf(os.Stderr, "c4sh: cp: %s: %v\n", cd.c4mFile, gErr)
			failed = true
			continue
		}

		if sErr := saveManifest(cd.c4mFile, m); sErr != nil {
			fmt.Fprintf(os.Stderr, "c4sh: cp: %v\n", sErr)
			failed = true
		}
	}
	if failed {
		nameCleared(lost)
		osExit(1)
	}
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
	l := new(lister)
	parent, err := ensureDirPath(m, dstSub, srcDir, l)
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
		t, err := mergeSubtree(m, parent, sub, l)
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
// Each folder on the way, and dstSub itself, is opened (lister).
func ensureDirPath(m *c4m.Manifest, dstSub string, srcDir *c4m.Entry, l *lister) (*c4m.Entry, error) {
	dstSub = strings.Trim(dstSub, "/")
	if dstSub == "" {
		return nil, nil
	}
	parts := strings.Split(dstSub, "/")
	var parent *c4m.Entry
	for i, part := range parts {
		if e := childNamed(m, parent, part+"/"); e != nil {
			if err := l.open(m, e); err != nil {
				return nil, err
			}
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
func mergeSubtree(m *c4m.Manifest, parent *c4m.Entry, sub []*c4m.Entry, l *lister) ([]*c4m.Entry, error) {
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
		// One folder, by C4 ID: there is nothing to merge, and nothing to
		// read where either is one line.
		oneLine := len(sub) == 1 && !top.C4ID.IsNil() && top.C4ID != emptyID
		if (oneLine || isOneLine(m, existing)) && top.C4ID == existing.C4ID {
			return nil, nil
		}
		if err := l.open(m, existing); err != nil {
			return nil, err
		}
		rest := sub[1:]
		if oneLine {
			listing, err := l.listing(m.EntryPath(existing), top.C4ID)
			if err != nil {
				return nil, err
			}
			rest = listing.Entries
			for _, e := range rest {
				e.Depth = 1
			}
		}
		touched := []*c4m.Entry{existing}
		for _, e := range rest {
			e.Depth--
		}
		for _, child := range splitTopLevel(rest) {
			t, err := mergeSubtree(m, existing, child, l)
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
		return contentNotHere(e.Name, e.C4ID, err)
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
