package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/Avalanche-io/c4"
	"github.com/Avalanche-io/c4/c4m"
	c4store "github.com/Avalanche-io/c4/store"
)

// A c4m can hold a folder as one line: its C4 ID, with nothing listed under
// it, as `c4 cat ID` prints a stored description. What the folder holds is
// its listing, which the store has under that C4 ID when the c4m was made
// here. A verb that looks inside such a folder, or changes something in it,
// opens it first: its listing is read, and its children take their place
// under its line. Only the folders on the way are opened, so an edit leaves
// every other line as it was.
//
// Through 1.0.28 such a folder was taken for an empty one. ls listed
// nothing, a copy out of it made an empty folder, and any edit in it saved
// the c4m with the folder holding only what the edit put there.

// lister reads folders' listings from the configured store, opened the
// first time one is needed.
type lister struct {
	s      c4store.Store
	err    error
	opened bool
}

// notHere says why a folder's listing or a file's content can't be used, in
// c4's own words: it is not local, there is no store it could be in, or
// the store can't be read (err).
type notHere struct {
	what    string // "listing" or "content"
	path    string
	id      c4.ID
	noStore bool
	err     error
}

func (n notHere) Error() string {
	switch {
	case n.err != nil && n.what == "listing":
		return fmt.Sprintf("%s: can't read its listing from the store: %s: %v", n.path, n.id, n.err)
	case n.err != nil:
		return fmt.Sprintf("%s: can't read its content from the store: %s: %v", n.path, n.id, n.err)
	case n.noStore:
		return fmt.Sprintf("%s: %s not local (no store configured): %s", n.path, n.what, n.id)
	}
	return fmt.Sprintf("%s: %s not local: %s", n.path, n.what, n.id)
}

// contentNotHere is notHere for a file's content that s failed to open.
func contentNotHere(name string, id c4.ID, err error) notHere {
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return notHere{what: "content", path: name, id: id, err: err}
}

// listing returns the listing of the folder at p, C4 ID id. The bytes are
// checked against id, and the object must be a folder's listing: one level
// of c4m text in the form a C4 ID is made from.
func (l *lister) listing(p string, id c4.ID) (*c4m.Manifest, error) {
	if !l.opened {
		l.s, l.err = c4store.OpenStore()
		l.opened = true
	}
	no := notHere{what: "listing", path: p, id: id}
	if l.err != nil {
		no.err = l.err
		return nil, no
	}
	if l.s == nil {
		no.noStore = true
		return nil, no
	}
	rc, err := l.s.Open(id)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			no.err = err
		}
		return nil, no
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		no.err = err
		return nil, no
	}
	if c4.Identify(bytes.NewReader(data)) != id {
		no.err = errors.New("the store's bytes are not this C4 ID")
		return nil, no
	}
	if _, based := namedBase(data); !based {
		if sub, err := c4m.Unmarshal(data); err == nil && oneLevel(sub) && sub.ComputeC4ID() == id {
			return sub, nil
		}
	}
	no.err = errors.New("the object is not a folder's listing")
	return nil, no
}

func oneLevel(m *c4m.Manifest) bool {
	for _, e := range m.Entries {
		if e.Depth != 0 {
			return false
		}
	}
	return true
}

// isOneLine reports whether e, an entry of m, is a folder given as one
// line: a C4 ID other than the empty folder's, and nothing listed under it.
func isOneLine(m *c4m.Manifest, e *c4m.Entry) bool {
	return e != nil && e.IsDir() && !e.C4ID.IsNil() && e.C4ID != emptyID && len(m.Children(e)) == 0
}

// open lists the folder e of m, if it is one line.
func (l *lister) open(m *c4m.Manifest, e *c4m.Entry) error {
	if !isOneLine(m, e) {
		return nil
	}
	sub, err := l.listing(m.EntryPath(e), e.C4ID)
	if err != nil {
		return err
	}
	for _, c := range sub.Entries {
		c.Depth = e.Depth + 1
	}
	placeSubtree(m, e, sub.Entries)
	return nil
}

// openTo opens every folder on the way to sub, a path in m, so that sub can
// be looked up. It stops at a name that isn't there.
func (l *lister) openTo(m *c4m.Manifest, sub string) error {
	parts := strings.Split(strings.Trim(path.Clean(sub), "/"), "/")
	for i := 1; i < len(parts); i++ {
		e := m.GetEntry(strings.Join(parts[:i], "/") + "/")
		if e == nil {
			return nil
		}
		if err := l.open(m, e); err != nil {
			return err
		}
	}
	return nil
}

// openAt opens every folder on the way to sub and, when sub is a folder,
// sub itself, so that what it holds can be read.
func (l *lister) openAt(m *c4m.Manifest, sub string) error {
	if err := l.openTo(m, sub); err != nil {
		return err
	}
	if sub = strings.Trim(sub, "/"); sub == "" {
		return nil
	}
	return l.open(m, m.GetEntry(sub+"/"))
}

// openUnder opens e, a folder of m, and every folder below it; all of m
// when e is nil. It returns the folders it opened and, for each it
// couldn't, why; those stay one line.
func (l *lister) openUnder(m *c4m.Manifest, e *c4m.Entry) (opened map[*c4m.Entry]bool, missing []error) {
	opened = make(map[*c4m.Entry]bool)
	out := make([]*c4m.Entry, 0, len(m.Entries))
	// expand appends what e's listing names, and all that is below it.
	var expand func(e *c4m.Entry, p string)
	expand = func(e *c4m.Entry, p string) {
		sub, err := l.listing(p, e.C4ID)
		if err != nil {
			missing = append(missing, err)
			return
		}
		opened[e] = true
		for _, c := range sub.Entries {
			c.Depth = e.Depth + 1
			out = append(out, c)
			if c.IsDir() && !c.C4ID.IsNil() && c.C4ID != emptyID {
				expand(c, p+c.Name)
			}
		}
	}
	within := e == nil
	for _, x := range m.Entries {
		if e != nil {
			switch {
			case x == e:
				within = true
			case within && x.Depth <= e.Depth:
				within = false
			}
		}
		out = append(out, x)
		if within && isOneLine(m, x) {
			expand(x, m.EntryPath(x))
		}
	}
	m.Entries = out
	m.InvalidateIndex()
	return opened, missing
}

// dieNotHere names each thing in missing and exits 1. verb begins each
// line; last says what they are and what was left alone.
func dieNotHere(verb string, missing []error, last string) {
	for _, e := range missing {
		fmt.Fprintf(os.Stderr, "c4sh: %s: %v\n", verb, e)
	}
	die("%s: %s", verb, last)
}

// contentsNotHere names each of ids by a path in m that needs it, and
// returns how many files need them all.
func contentsNotHere(m *c4m.Manifest, ids []c4.ID) (missing []error, files int) {
	paths := make(map[c4.ID][]string)
	for _, e := range m.Entries {
		if !e.IsDir() {
			paths[e.C4ID] = append(paths[e.C4ID], m.EntryPath(e))
		}
	}
	for _, id := range ids {
		ps := paths[id]
		name := "content"
		switch {
		case len(ps) == 1:
			name = ps[0]
		case len(ps) == 2:
			name = ps[0] + " (and 1 more path)"
		case len(ps) > 2:
			name = fmt.Sprintf("%s (and %d more paths)", ps[0], len(ps)-1)
		}
		missing = append(missing, notHere{what: "content", path: name, id: id})
		files += len(ps)
	}
	return missing, files
}

// countOf is n of noun, with the verb that agrees: "1 file is", "3 files
// are".
func countOf(n int, noun string) string {
	if n == 1 {
		return "1 " + noun + " is"
	}
	return fmt.Sprintf("%d %ss are", n, noun)
}
