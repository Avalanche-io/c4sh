#!/bin/bash
# make.sh C4_RELEASED C4_NEXT: remake this folder's c4m files with core's own
# c4 CLI. C4_RELEASED is c4 1.0.26 (its `c4 diff` ends a section with the
# new state's bare C4 ID); C4_NEXT is c4 from core release/1.0.27 (it
# doesn't). Every file here is one of those commands' stdout, unedited.
#
# Trees (every file dated 2026-01-02T03:04:00Z, every folder 2025-01-01T01:01:00Z):
#   t0 = {in.txt "in\n"}                                   the base
#   ta = {in.txt, a.txt "a\n"}                             one entry added
#   tb = {in.txt, a.txt, c.txt "c\n"}                      two entries added
#   tc = {in.txt, a.txt, b.txt "b\n"}                      after ta, b.txt added
set -eu
OLD=$1; NEW=$2
HERE=$(cd "$(dirname "$0")" && pwd)
W=$(mktemp -d)
trap 'rm -rf "$W"' EXIT
export TZ=UTC HOME=$W/home USERPROFILE=$W/home C4_STORE=$W/store
mkdir -p "$W/home" "$W/store"
cd "$W"
mk() { local d=$1; shift; mkdir -p "$d"; while [ $# -gt 0 ]; do printf '%s\n' "$2" > "$d/$1"; shift 2; done
       touch -t 202601020304 "$d"/*; touch -t 202501010101 "$d"; }
mk t0 in.txt in
mk ta in.txt in a.txt a
mk tb in.txt in a.txt a c.txt c
mk tc in.txt in a.txt a b.txt b
for t in t0 ta tb tc; do "$NEW" id -s "$t" > /dev/null; done

"$NEW" diff t0 ta > "$HERE/one-entry.c4m"
"$OLD" diff t0 ta > "$HERE/one-entry-trailing-id.c4m"
"$NEW" diff t0 tb > "$HERE/two-entries.c4m"
"$OLD" diff t0 tb > "$HERE/two-entries-trailing-id.c4m"
"$NEW" diff -e t0 tb > "$HERE/two-entries-pretty.c4m"
{ "$NEW" diff t0 ta; "$NEW" diff ta tc; } > "$HERE/two-sections.c4m"
{ "$OLD" diff t0 ta; "$OLD" diff ta tc; } > "$HERE/two-sections-trailing-id.c4m"
