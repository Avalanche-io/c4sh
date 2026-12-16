package main

import (
	"crypto/sha512"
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
)

// cp never removes or writes over a file's only copy without keeping it.
//
// Onto files that already exist cp behaves as cp -R: it writes what the
// source names and leaves everything else alone. A file it writes over is
// lost when its C4 ID appears among none of the files the source names; a
// file that can't be read has no C4 ID, so it is always lost. Before
// anything is written, the bytes of each lost file are put in the store
// and read back. A file that can't be read can't be kept, and with no
// store configured nothing can be: either way the copy is refused, exit 1,
// naming each file, with nothing written.

// lostFile is a file a copy would write over, whose bytes it would lose.
type lostFile struct {
	path string
	id   c4.ID // nil when it couldn't be read
	err  error // why it couldn't be read
}

// identifyFile returns the C4 ID of the bytes at path, or the read's error.
func identifyFile(path string) (c4.ID, error) {
	f, err := os.Open(path)
	if err != nil {
		return c4.ID{}, err
	}
	defer f.Close()
	h := sha512.New()
	if _, err := io.Copy(h, f); err != nil {
		return c4.ID{}, err
	}
	var id c4.ID
	copy(id[:], h.Sum(nil))
	return id, nil
}

func idSet(ids ...c4.ID) map[c4.ID]bool {
	s := make(map[c4.ID]bool, len(ids))
	for _, id := range ids {
		s[id] = true
	}
	return s
}

// lostBytes returns, in path order, each regular file among paths whose
// bytes are not among inTarget. A path holding nothing, a folder or a link is
// no file's bytes.
func lostBytes(paths []string, inTarget map[c4.ID]bool) []lostFile {
	var lost []lostFile
	seen := map[string]bool{}
	for _, p := range paths {
		if seen[p] {
			continue
		}
		seen[p] = true
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		id, err := identifyFile(p)
		if err != nil {
			lost = append(lost, lostFile{path: p, err: err})
			continue
		}
		if !inTarget[id] {
			lost = append(lost, lostFile{path: p, id: id})
		}
	}
	sort.Slice(lost, func(i, j int) bool { return lost[i].path < lost[j].path })
	return lost
}

// keepLost puts the bytes of each lost file in store and reads them back,
// or refuses the copy, exit 1, before anything is written: when a file
// can't be read, when store is nil (none configured), or when keeping
// fails.
func keepLost(store c4store.Store, lost []lostFile) {
	if len(lost) == 0 {
		return
	}
	var unread []string
	for _, f := range lost {
		if f.err != nil {
			unread = append(unread, fmt.Sprintf("%s (%v)", f.path, f.err))
		}
	}
	if len(unread) > 0 {
		die("cp: %s can't be read, so its bytes can't be kept before it is written over; nothing was written", listPaths(unread))
	}
	if store == nil {
		paths := make([]string, len(lost))
		for i, f := range lost {
			paths[i] = f.path
		}
		die("cp: %s would be written over, and no store is configured to keep the bytes; set C4_STORE, or move it out of the way first; nothing was written", listPaths(paths))
	}
	for _, f := range lost {
		if err := keepFile(store, f); err != nil {
			die("cp: %s: its bytes couldn't be kept in the store before it is written over: %v; nothing was written", f.path, err)
		}
	}
}

// listPaths names up to five paths, then how many more.
func listPaths(paths []string) string {
	const shown = 5
	if len(paths) > shown {
		return fmt.Sprintf("%s, and %d more", strings.Join(paths[:shown], ", "), len(paths)-shown)
	}
	return strings.Join(paths, ", ")
}

// keepFile stores f's bytes and reads them back from the store.
func keepFile(store c4store.Store, f lostFile) error {
	if !store.Has(f.id) {
		r, err := os.Open(f.path)
		if err != nil {
			return err
		}
		id, err := store.Put(r)
		r.Close()
		if err != nil {
			return err
		}
		if id != f.id {
			return fmt.Errorf("it changed while it was read (%s, then %s)", f.id, id)
		}
	}
	if sy, ok := store.(c4store.Syncer); ok {
		if err := sy.Sync(); err != nil {
			return err
		}
	}
	rc, err := store.Open(f.id)
	if err != nil {
		return err
	}
	defer rc.Close()
	h := sha512.New()
	if _, err := io.Copy(h, rc); err != nil {
		return err
	}
	var got c4.ID
	copy(got[:], h.Sum(nil))
	if got != f.id {
		return fmt.Errorf("the store gives back other bytes (%s) for %s", got, f.id)
	}
	return nil
}

// asCpR makes a plan that makes a folder equal to a c4m into cp -R: no
// removal, and a file moved away from a name the c4m doesn't give is
// copied instead, so that name keeps it.
func asCpR(plan *reconcile.Plan) {
	ops := plan.Operations[:0]
	for _, op := range plan.Operations {
		switch op.Type {
		case reconcile.OpRemove, reconcile.OpRmdir:
			continue
		case reconcile.OpMove:
			op.Type, op.SrcPath = reconcile.OpCreate, ""
		}
		ops = append(ops, op)
	}
	plan.Operations = ops
}

// overwrittenBy lists the paths a plan for the folder dst writes a file or
// link at, each under dst as it was given.
func overwrittenBy(plan *reconcile.Plan, dst string) []string {
	abs, _ := filepath.Abs(dst)
	var paths []string
	for _, op := range plan.Operations {
		switch op.Type {
		case reconcile.OpCreate, reconcile.OpSymlink, reconcile.OpMove:
			p := op.Path
			if rel, err := filepath.Rel(abs, p); err == nil {
				p = filepath.Join(dst, rel)
			}
			paths = append(paths, p)
		}
	}
	return paths
}

// survivingIDs is the C4 ID of every file the c4m names: its listed files
// and each file the plan writes (a folded range's frames among them).
func survivingIDs(m *c4m.Manifest, plan *reconcile.Plan) map[c4.ID]bool {
	inTarget := map[c4.ID]bool{}
	for _, e := range m.Entries {
		if e.IsDir() || e.IsSequence || e.Target != "" || e.C4ID.IsNil() {
			continue
		}
		inTarget[e.C4ID] = true
	}
	for _, op := range plan.Operations {
		if op.Type == reconcile.OpCreate || op.Type == reconcile.OpMove {
			inTarget[op.ContentID] = true
		}
	}
	return inTarget
}

// anyContent is a content source that says it holds everything and serves
// nothing: a plan made with it lists what a copy would write, and is never
// applied.
type anyContent struct{}

func (anyContent) Has(c4.ID) bool                    { return true }
func (anyContent) Open(c4.ID) (io.ReadCloser, error) { return nil, fs.ErrNotExist }

// lostInFolders returns the files the copy of the folder src into each of
// folders would write over and lose: a destination file where src has a
// file, holding bytes no file under src holds. Only a file the copy writes
// over is read; src is read whole only when one of them differs from the
// file written over it.
func lostInFolders(src string, folders []string) []lostFile {
	type pair struct{ dst, src string }
	var pairs []pair
	filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		rel, _ := filepath.Rel(src, p)
		for _, f := range folders {
			dst := filepath.Join(f, rel)
			if info, err := os.Lstat(dst); err == nil && info.Mode().IsRegular() {
				pairs = append(pairs, pair{dst, p})
			}
		}
		return nil
	})
	var differ []string
	for _, pr := range pairs {
		dstID, dErr := identifyFile(pr.dst)
		srcID, sErr := identifyFile(pr.src)
		if dErr == nil && sErr == nil && dstID == srcID {
			continue
		}
		differ = append(differ, pr.dst)
	}
	if len(differ) == 0 {
		return nil
	}
	inTarget := map[c4.ID]bool{}
	if m, err := scan.Dir(src, scan.WithMode(scan.ModeFull)); err == nil {
		for _, e := range m.Entries {
			if !e.IsDir() && e.Target == "" && !e.C4ID.IsNil() {
				inTarget[e.C4ID] = true
			}
		}
	}
	return lostBytes(differ, inTarget)
}

// dieNoStore refuses a copy that needs content from a store when none is
// configured, saying how to configure one.
func dieNoStore() {
	_, err := openStore()
	die("cp: store: %v", err)
}

// clearKept removes each file whose bytes keepLost kept, so a copy that
// won't write over lost bytes can write there. A removal that fails ends
// the run, naming every path already cleared.
func clearKept(kept []lostFile) {
	for i, f := range kept {
		if err := os.Remove(f.path); err != nil {
			nameCleared(kept[:i])
			die("cp: %s: couldn't be cleared for the copy: %v; nothing was copied", f.path, err)
		}
	}
}

// nameCleared says, for each cleared path, the C4 ID its old bytes are
// kept under in the store, and how to put them back.
func nameCleared(cleared []lostFile) {
	for _, f := range cleared {
		fmt.Fprintf(os.Stderr, "c4sh: cp: %s was cleared for the copy; its old bytes are in the store as %s (c4 cat %s > %s puts them back)\n", f.path, f.id, f.id, f.path)
	}
}
