# Changelog

## 1.0.27 (unreleased)

- ⚠ `eval "$(c4sh shell-init)"` broke a shell running `set -u` (nounset).
  Through 1.0.26 it loaded, but every wrapper (`ls`, `cat`, `cp`, `mv`,
  `rm`, `mkdir`) stopped with "C4_CONTEXT: unbound variable" (exit 127)
  outside a c4m and after leaving one, and the prompt helper printed the
  same error, in bash and zsh alike. On the 1.0.27 line before this fix,
  loading itself failed: bash on `ZSH_VERSION`, zsh on `aliases[cat]`.
  Every variable the script may find unset is now read guarded
  (`${C4_CONTEXT:-}`, `${ZSH_VERSION:-}`, `${aliases[cat]:-}`), so it works
  the same with or without `set -u`.

- ⚠ `c4sh cp` of one path from inside a c4m, with content the store
  lacks, reported success. Through 1.0.26, `c4sh cp X.c4m:FILE DEST`,
  `c4sh cp X.c4m:SUB/ DIR/` and `c4sh cp X.c4m: DIR/` with a one-entry c4m
  printed "c4sh: cp: content not found for NAME (C4 ID)" and exited 0,
  having written nothing. Now each exits 1, naming the missing C4 ID, with
  nothing written (427937d). A c4m naming several entries was already
  refused with exit 1.

- ⚠ `c4sh pool` and `c4sh ingest` take an object only when its bytes are
  its C4 ID. A store whose object for a file held other bytes made pool
  put them into the bundle under their own C4 ID, which the c4m names
  nowhere, and report the bundle complete (rc 0); ingest then took them in
  and reported success, and the gap first showed when extract.sh warned
  that the file's object was missing. Now pool counts such an object as
  missing, naming its path and C4 ID (rc 1), and keeps the wrong bytes out
  of the bundle; ingest names every object the bundle's c4m needs that the
  store still lacks afterwards (rc 1). The c4m copies (pool's into the
  bundle, ingest's into the current folder) are written beside and
  renamed, so an interrupted copy can't leave one cut short, and ingest no
  longer replaces a different c4m of the same name already in the current
  folder: it says so and fails, as cp refuses a destination c4m it can't
  take.

- ⚠ `c4sh cp X.c4m:FILE DEST`, which writes one file itself rather than
  through core's reconcile, now follows reconcile's rules. An entry with a
  null C4 ID (content the c4m doesn't know) leaves an existing DEST
  exactly as it is and creates none, rc 0, with a line on stderr naming
  the path; every released c4sh truncated an existing DEST to 0 bytes, or
  created an empty one, silently. And the bytes are written beside DEST,
  checked against the entry's C4 ID, synced and renamed over it: a store
  returning other or fewer bytes leaves DEST as it was and names the
  object, where released c4sh truncated DEST first and wrote whatever the
  store returned, rc 0.

- ⚠ `c4sh cp` into a destination c4m that exists but does not decode (`cp
  X.c4m: DEST.c4m:`, `cp FILE DEST.c4m:`) wrote over it, in every released
  c4sh, with a c4m holding only what was copied in: rc 0, nothing said,
  and everything DEST described gone. cp now creates a destination c4m
  only when it does not exist; one that does not decode is refused before
  anything is written, naming the file and the line and field the decoder
  stopped at.

- ⚠ A c4m whose first line names a base (an earlier description's C4 ID,
  as `c4 diff` writes) holds only the changes after it. Released c4sh
  takes one section over a base for the whole tree and `cp x.c4m: DIR/`
  removes what only the base names, exit 0, silently, when the section
  names two or more entries; with an empty store their bytes are in no
  file and no store. A one-entry section was copied as a single file until
  427937d (unreleased), which treats it as a folder like any other. The
  form `c4 diff` 1.0.26 writes, ending with the new state's bare C4 ID,
  was refused by the decoder ("empty patch section"); the form without it,
  as `c4 diff` 1.0.27 writes, was not. The verbs that rewrite a c4m (cp
  into it, mv, mkdir, cp to another c4m) saved one without its base line,
  so it described a smaller tree, and ls, cat, pool and rsync showed or
  sent only what follows the base. c4sh doesn't read a base, so every verb
  that reads a c4m as a tree now refuses one, naming the base, before
  anything changes.

- ⚠ `c4sh mv X.c4m:DIR/FILE X.c4m:OTHER/` put the file in the wrong place,
  and could move other files the command never named. Through 1.0.26 it
  wrote the moved entry under the source folder's parent, not under OTHER,
  and left the source folder's line where it was, followed by whatever
  came after it in the c4m. Measured on the Homebrew c4sh 1.0.26, each
  result materialised with `c4 patch` 1.0.26, `mv X.c4m:shots/s010/a.exr
  X.c4m:docs/`, rc 0, nothing printed:
  - on a c4m of `docs/readme.txt`, `shots/s010/a.exr`, `shots/s010/b.exr`:
    the result holds `shots/a.exr` (not `docs/a.exr`), `shots/s010/b.exr`
    and `docs/readme.txt`;
  - on the same tree with a sibling folder after it, `shots/s020/c.exr`
    (and `top.exr`): the result holds `shots/a.exr`,
    **`shots/s020/b.exr`** (b.exr, never named, now reads back under the
    sibling folder), `shots/s020/c.exr`, `docs/readme.txt` and `top.exr`,
    with `shots/s010/` empty.
  The moved entry now goes directly under OTHER, every other line keeps
  its place, and the folders above both are re-derived: on both trees the
  result holds `docs/a.exr`, `docs/readme.txt` and `shots/s010/b.exr`
  (and on the second, `shots/s020/c.exr` and `top.exr`).
- ⚠ `c4sh rm -rf X.c4m:DIR/` removed nothing and reported success. Through
  1.0.26 a `c4m:path` argument wasn't resolved: measured on the Homebrew
  c4sh 1.0.26, `rm -rf X.c4m:shots/s010/` on the two c4m files above exited
  0, printed nothing, and left the c4m byte for byte as it was. It now
  removes the folder and everything under it from the c4m and re-derives
  the folders above it (`docs/readme.txt` alone on the first tree). A path
  that isn't there is refused, naming it (rc 1), except with `-f`, which
  ignores it as `rm -f` ignores a missing file.
- ⚠ `c4sh cp src.c4m:DIR/FILE dst.c4m:DEST/` put the file in the wrong
  place whenever the source file was below the source c4m's root. Through
  1.0.26 the line went at the end of the destination c4m, so the file read
  back under the destination's last folder (`zzz/d.txt` for `other/`).
  On the 1.0.27 line before this fix it kept its source depth instead. It
  then read back inside another folder, and `c4 patch` or `c4sh cp`
  extracting the c4m could write its bytes over a different file of the
  same name there. Both exited 0. The file is now written directly under
  DEST, a file of the same name there is replaced as `cp -R` replaces it,
  no other line changes, and the folders above it are re-derived. A file
  at the source's root was always placed correctly.
- ⚠ `c4sh rsync` sent the whole local store, including content the c4m
  does not name, and a pull fetched the whole remote store. A push now
  sends only the objects the c4m names (its files' content, and the
  listings and range ID lists it references), each placed where the
  remote's store looks for it, flat or split. A pull fetches only what the
  pulled c4m names. The counts it prints are what it sent or fetched, and a
  file whose content is missing is named and makes it exit 1.
- ⚠ `c4sh cp x.c4m: dir/` didn't write a folded range: it stopped with
  "missing content" for the range's own C4 ID. It now writes each frame,
  named from the range and with its own content, so a re-scan with
  `c4 id -S` gives back the c4m's description ID (core's range fix).
- ⚠ `c4sh cp x.c4m: dir/` with a read-only folder in the c4m wrote it
  empty, and into a new target folder wrote nothing: the folder's mode was
  set before its contents. It now writes the contents first and the modes
  last (core's read-only folder fix).
- Built on core release/1.0.27 7d036c5, as a pseudo-version; the suite
  release moves it to v1.0.27.
