package main

import (
	"os"
	"strings"
)

// operands says what a command accepts where a name is given: paths on
// disk (a file or a folder) as well as c4m files, or c4m files only.
type operands int

const (
	pathsOrC4m operands = iota // a file or folder on disk, or a c4m
	c4mFiles                   // a c4m file only
)

// accepts reports whether a command taking these operands could mean the
// path on disk described by info. Any regular file can be a c4m, so a file
// is an operand of both kinds; a folder is an operand only where paths are.
func (k operands) accepts(info os.FileInfo) bool {
	return k == pathsOrC4m || info.Mode().IsRegular()
}

// c4mForBareName is the one place c4sh reads a name given without a colon
// or a .c4m suffix as NAME.c4m. It returns NAME.c4m when that file exists.
//
// A name spelled with a leading "./" names that path itself and is never
// read as a c4m (NAME/ never is either: there is no NAME/.c4m). A bare NAME is refused when it could
// mean two things the command accepts: NAME.c4m, and NAME itself on disk.
// The refusal comes before anything is read or written and names both and
// the two spellings that pick one; c4sh never chooses. Through 1.0.27 it
// always took NAME.c4m, so with a folder project/ beside project.c4m,
// `c4sh cp project Y.c4m:` copied the c4m, `ls project` listed it and
// `cd project` entered it, rc 0, silently.
func c4mForBareName(name string, k operands) (string, bool) {
	if name == "" || strings.HasPrefix(name, "./") || strings.HasSuffix(name, ".c4m") {
		return "", false
	}
	c4mFile := name + ".c4m"
	if _, err := os.Stat(c4mFile); err != nil {
		return "", false
	}
	info, err := os.Stat(name)
	if err != nil || !k.accepts(info) {
		return c4mFile, true
	}
	if info.IsDir() {
		die("%s is ambiguous: it names both the folder %s/ and the c4m %s; nothing was done. Use %s/ for the folder or %s: for the c4m",
			name, name, c4mFile, name, c4mFile)
	}
	die("%s is ambiguous: it names both the file ./%s and the c4m %s; nothing was done. Use ./%s for the file or %s: for the c4m",
		name, name, c4mFile, name, c4mFile)
	return "", false
}
