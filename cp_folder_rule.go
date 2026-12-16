package main

import (
	"os"
	"path"
	"strings"

	"github.com/Avalanche-io/c4/c4m"
)

// c4sh cp copies a folder by one rule on every platform (ledger S112):
//
//   - A source folder named WITHOUT a trailing slash is copied as itself:
//     into a destination folder that exists, it lands under its own name,
//     as BSD and GNU cp -R both put it.
//   - Named WITH a trailing slash, its contents are copied, as BSD cp and
//     rsync copy them. GNU cp ignores the slash.
//   - A destination that doesn't exist becomes the copy, under that name.
//
// The root of a c4m (X.c4m:) has no name of its own and always gives its
// contents, as a folder named "." does. Through 1.0.27 a folder named
// without a slash had its contents copied into an existing destination,
// one level too high, rc 0, in every direction.

// folderAsItself reports whether a folder source spelled this way is
// copied as itself rather than as its contents.
func folderAsItself(spelling string) bool {
	if spelling == "" || strings.HasSuffix(spelling, "/") {
		return false
	}
	return spelling != "." && !strings.HasSuffix(spelling, "/.")
}

// c4mFolderExists reports whether sub names a folder that exists in m, the
// c4m at c4mFile: the root when that file exists, else a folder entry.
func c4mFolderExists(c4mFile string, m *c4m.Manifest, sub string) bool {
	sub = strings.Trim(sub, "/")
	if sub == "" {
		_, err := os.Stat(c4mFile)
		return err == nil
	}
	return m.GetEntry(sub+"/") != nil
}

// underItsName is sub with name appended as a folder.
func underItsName(sub, name string) string {
	return path.Join(strings.Trim(sub, "/"), strings.TrimSuffix(name, "/")) + "/"
}

// folderWithContents is the folder target followed by everything under it,
// the folder at depth 0: the copy of a folder as itself.
func folderWithContents(m *c4m.Manifest, target *c4m.Entry) []resolvedEntry {
	out := []resolvedEntry{{entry: target, relPath: target.Name, depthOffset: 0}}
	for _, e := range m.Descendants(target) {
		out = append(out, resolvedEntry{entry: e, relPath: e.Name, depthOffset: e.Depth - target.Depth})
	}
	return out
}
