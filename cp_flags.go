package main

import (
	"fmt"
	"os"
	"strings"
)

// cpFlagsRead are the letters cp reads in a copy involving a c4m, each for
// the meaning it has there:
//
//	-r, -R  a c4m copy is always recursive
//	-f      cp never prompts; a file written over is kept or the copy refused
//	-P      a link is copied as a link
//	-p, -a  mode and modification time are kept, as a c4m holds them
//	-X      a c4m holds no extended attributes
//
// so each gives what no flag gives. Every other flag would be dropped
// without doing what was asked, so it is refused before anything is done.
const cpFlagsRead = "rRfPpaX"

// splitCpArgs separates cp's flags from its operands. Before "--", an
// argument starting with "-" is a flag unless it names a c4m (holds ":" or
// ".c4m"), or is "-" alone; "--" ends the flags and is neither.
func splitCpArgs(args []string) (flags, operands []string) {
	ended := false
	for _, a := range args {
		switch {
		case ended:
			operands = append(operands, a)
		case a == "--":
			ended = true
		case len(a) > 1 && strings.HasPrefix(a, "-") && !strings.Contains(a, ".c4m") && !strings.Contains(a, ":"):
			flags = append(flags, a)
		default:
			operands = append(operands, a)
		}
	}
	return flags, operands
}

// refuseCpFlags ends the run, exit 1, before anything is done, when a flag
// isn't one cp reads in a copy involving a c4m. Combined letters are judged
// one by one; a long option is refused whole. Through 1.0.27 every flag was
// dropped without a word, so cp -n X.c4m: DIR/ still wrote over DIR's files.
func refuseCpFlags(flags []string) {
	for _, f := range flags {
		bad := f
		if !strings.HasPrefix(f, "--") {
			bad = ""
			for _, c := range f[1:] {
				if !strings.ContainsRune(cpFlagsRead, c) {
					bad = "-" + string(c)
					break
				}
			}
		}
		if bad == "" {
			continue
		}
		fmt.Fprintf(os.Stderr, "c4sh: cp: %s is not supported in a copy involving a c4m file (cp reads only -r, -R, -f, -P, -p, -a and -X there); nothing was done\n", bad)
		osExit(1)
	}
}
