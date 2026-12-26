package main

import (
	"bytes"
	errs "errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Avalanche-io/c4"
	c4store "github.com/Avalanche-io/c4/store"
)

// runIngest implements "c4sh ingest <bundle>" — absorb a pool's content
// into the local store. Copies all store objects from the bundle into
// the configured C4_STORE, making the bundle's c4m files locally usable.
func runIngest(args []string) {
	if len(args) < 1 {
		die("ingest: usage: c4sh ingest <bundle-dir>")
	}

	bundleDir := args[0]

	// Find the pool store inside the bundle
	poolStorePath := filepath.Join(bundleDir, "store")
	if _, err := os.Stat(poolStorePath); err != nil {
		die("ingest: no store/ directory in %s", bundleDir)
	}

	poolStore, err := c4store.NewTreeStore(poolStorePath)
	if err != nil {
		die("ingest: open pool store: %v", err)
	}

	// Open local store
	localStore, err := openStore()
	if err != nil {
		die("ingest: %v", err)
	}

	// Every c4m in the bundle is read before anything is taken in: one that
	// names a base (a message fragment) or doesn't decode refuses the
	// ingest, with nothing copied into the store or here. Through 1.0.27 the
	// objects and the c4m were copied first, and the refusal ("nothing was
	// changed") was followed by "… ready", exit 1.
	if entries, err := os.ReadDir(bundleDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".c4m") {
				continue
			}
			if _, err := loadManifest(filepath.Join(bundleDir, e.Name())); err != nil {
				die("ingest: %v; nothing was taken in", err)
			}
		}
	}

	// Walk pool store and copy missing objects. Each is read through a
	// check of its bytes against its C4 ID: bytes that are not it fail the
	// copy, so nothing enters the store under another ID. Through 1.0.26
	// they went in under their own ID and counted as copied.
	checked := c4store.NewValidating(poolStore)
	var copied, skipped, errors int
	walkTreeStore(poolStorePath, func(id c4.ID) {
		if localStore.Has(id) {
			skipped++
			return
		}

		rc, err := checked.Open(id)
		if err != nil {
			fmt.Fprintf(os.Stderr, "c4sh: ingest: read %s: %v\n", id, err)
			errors++
			return
		}
		defer rc.Close()

		if _, err := localStore.Put(rc); err != nil {
			if errs.Is(err, c4store.ErrInvalidID) {
				fmt.Fprintf(os.Stderr, "c4sh: ingest: %s: the bundle's bytes are not this C4 ID; not taken in\n", id)
			} else {
				fmt.Fprintf(os.Stderr, "c4sh: ingest: store %s: %v\n", id, err)
			}
			errors++
			return
		}
		copied++
	})

	// Copy any c4m files from the bundle to current directory
	var manifests []string
	entries, _ := os.ReadDir(bundleDir)
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".c4m") {
			src := filepath.Join(bundleDir, e.Name())
			dst := e.Name()
			// Every object the c4m needs must now be in the store: one the
			// bundle lacked (or held wrong bytes for) is named.
			errors += reportUnheld(src, localStore)
			// A c4m of that name already here is kept: the same bytes need
			// no copy, and different ones are never replaced (as cp refuses
			// a destination c4m it can't take). Through 1.0.26 it was
			// replaced, silently.
			if here, err := os.ReadFile(dst); err == nil {
				there, rerr := os.ReadFile(src)
				if rerr == nil && bytes.Equal(here, there) {
					manifests = append(manifests, dst)
					continue
				}
				fmt.Fprintf(os.Stderr, "c4sh: ingest: %s: a different c4m of that name is already here; not replaced\n", dst)
				errors++
				continue
			}
			if err := copyFile(src, dst); err != nil {
				fmt.Fprintf(os.Stderr, "c4sh: ingest: copy %s: %v\n", e.Name(), err)
				errors++
			} else {
				manifests = append(manifests, dst)
			}
		}
	}

	fmt.Printf("Ingested: %d objects copied, %d already present", copied, skipped)
	if errors > 0 {
		fmt.Printf(", %d errors", errors)
	}
	fmt.Println()

	if len(manifests) > 0 {
		for _, m := range manifests {
			fmt.Printf("  %s ready\n", m)
		}
	}

	if errors > 0 {
		osExit(1)
	}
}

// reportUnheld names each object the c4m at file needs (file content, a
// folder listed without its children, a range's ID list and frames) that
// the store does not hold, and returns how many. A c4m that can't be read
// counts as one.
func reportUnheld(file string, s c4store.Store) int {
	m, err := loadManifest(file)
	if err != nil {
		fmt.Fprintf(os.Stderr, "c4sh: ingest: %s: %v\n", file, err)
		return 1
	}
	n := 0
	seen := make(map[c4.ID]bool)
	need := func(id c4.ID, name string) {
		if id.IsNil() || seen[id] {
			return
		}
		seen[id] = true
		if !s.Has(id) {
			fmt.Fprintf(os.Stderr, "c4sh: ingest: missing %s %s: not in the bundle\n", name, id)
			n++
		}
	}
	// What a folder given as one line holds is needed too (poolManifest).
	(&lister{s: s, opened: true}).openUnder(m, nil)
	for _, e := range m.Entries {
		if e.C4ID.IsNil() {
			continue
		}
		if poolNeedsObject(m, e) {
			need(e.C4ID, strings.TrimSuffix(m.EntryPath(e), "/"))
		}
		if e.IsSequence {
			dir := path.Dir(m.EntryPath(e))
			for _, f := range rangeFrames(m, e, s) {
				need(f.C4ID, path.Join(dir, f.Name))
			}
		}
	}
	return n
}

// walkTreeStore walks a TreeStore directory, calling fn for each C4 ID found.
// Handles the adaptive trie layout: walks 2-char prefix subdirectories
// recursively, yielding files whose names parse as valid C4 IDs.
func walkTreeStore(root string, fn func(c4.ID)) {
	filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		// Skip temp files
		if strings.HasPrefix(info.Name(), ".") {
			return nil
		}
		// Try to parse filename as C4 ID
		id, err := c4.Parse(info.Name())
		if err != nil {
			return nil
		}
		fn(id)
		return nil
	})
}
