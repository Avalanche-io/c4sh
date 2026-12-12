# Changelog

## 1.0.27 (unreleased)

- ⚠ `c4sh cp x.c4m: DIR/` with a c4m whose first line names a base (an
  earlier description's C4 ID, as `c4 diff` writes) deleted the files only
  the base holds, exit 0, silently; with an empty store their bytes were
  in no file and no store. That came with an unreleased change on the
  1.0.27 line (427937d, how cp extracts a folder); no released c4sh
  deletes there. Through 1.0.26 the verbs that rewrite a c4m (cp into it,
  mv, mkdir, cp to another c4m) saved such a file without its base line,
  so it described a smaller tree, and ls, cat, pool and rsync showed or
  sent only what followed the base. c4sh doesn't read a base, so every
  verb that reads a c4m as a tree now refuses one, naming the base, before
  anything changes.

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
