# Changelog

## 1.0.29

- ⚠ **Adding something to a folder a c4m gives as one line erased the rest
  of the folder from the c4m.** A c4m can hold a folder as its C4 ID with
  nothing listed under it, as `c4 cat ID` prints a stored description. In
  every release through 1.0.28 c4sh took such a folder for an empty one,
  exit 0, with nothing said:

  | Command                                                       | What it did                                                |
  | ------------------------------------------------------------- | ---------------------------------------------------------- |
  | `cp FILE X.c4m:sub/`, `cp DIR/ X.c4m:`, `mv` or `mkdir` in it | saved the c4m with `sub/` holding only what was put there  |
  | `cp X.c4m:sub DIR`, `cp X.c4m:sub Y.c4m:`                     | made an empty folder, an empty c4m                         |
  | `ls X.c4m:sub/`                                               | listed nothing                                             |
  | `pool`                                                        | said "0 missing"; the folder's files weren't in the bundle |
  | `cp`, `mv` and `rm` of `X.c4m:sub/FILE`                       | "not found", exit 1                                        |

  `c4 patch` of a c4m edited that way then removed those files from a
  folder. **If you have edited a c4m that `c4 cat ID` printed, check it.** A
  c4m made by `c4 id` or by `c4sh cp` lists every folder and was never
  affected.

  **Local work needs nothing new.** `c4 id -s` stores every folder's
  listing, and c4sh now reads the ones it needs and says nothing. The
  exception is a store filled by `c4` 1.0.9 or earlier: run `c4 id -s` on the
  folder again, and use the c4m it prints. An edit
  opens the folders on the way to it; every other line stays as it was. No
  file's content is needed, except where it always was.

  A c4m that came from elsewhere may be ahead of its listings. A command
  that needs one then stops, exit 1, with the c4m as it was:
  `c4sh: cp: sub/: listing not local: c4…; nothing was changed`.

- What isn't local is said in `c4`'s words. A script that matches these
  messages needs changing; exit codes are as they were.

  | Command | 1.0.28                               | now                             |
  | ------- | ------------------------------------ | ------------------------------- |
  | `cat`   | `b: content not in store` and advice | `b: content not local: c4…`     |
  | `cp`    | `missing content c4…`                | `sub/b: content not local: c4…` |
  | `cp`    | `content not found for b (c4…)`      | `b: content not local: c4…`     |
  | `pool`  | `missing sub/b c4…`                  | `sub/b: content not local: c4…` |

- `c4sh cp EMPTY/ x.c4m: new/`, an empty folder copied to a c4m and to one
  or more folders, makes the folders, as `cp -R` does. Through 1.0.28 it
  wrote the c4m, made no `new/`, and exited 0. The same held for
  `cp EMPTY x.c4m: have` into a folder that exists: `have/EMPTY/` was
  missing. A copy of a folder with anything in it was right, and so was
  `cp EMPTY.c4m: new/`.

- A c4m refused because more than one folder line in a patch is wrong names
  the first of them on every run. In 1.0.28 it named a different one from run
  to run.

- When `cp` can't make a destination folder, it says so once and exits 1.
  Through 1.0.28, copying to several destinations printed the same line for
  every file and folder in the source, and an empty source exited 0 having
  made nothing. `cp X.c4m: new/` also printed it several times.

## 1.0.28

- ⚠ With a folder `project` and a file `project.c4m` side by side,
  `c4sh cd project`, `ls project` and `cp … project` used the c4m
  without saying so. Measured on 1.0.27: `cd project` entered the c4m,
  `ls project` listed it, `cp project Y.c4m:` copied the c4m's root
  instead of the folder, and `cp Y.c4m: project` and `cp extra.txt
  project` wrote into the c4m, each exit 0 and silent; `mv project …` and
  `rm -r project` said only "cannot move/remove the c4m root", never
  mentioning the folder. The same held with a plain file `project`. Now a
  bare `project` that could mean two things the command accepts is
  refused before anything is read or written, exit 1: "c4sh: project is
  ambiguous: it names both the folder project/ and the c4m project.c4m;
  nothing was done. Use project/ for the folder or project.c4m: for the
  c4m" (for a file, `./project`). With only one of the two present,
  nothing changes. A name spelled `./project` now always means the path
  on disk; 1.0.27 read it as `project.c4m` when that existed.

- ⚠ `c4sh cp` treats a folder as `cp -R` does, so a trailing slash
  matters. Where you will meet it, capturing a folder into a c4m twice:

  | Command                   | First run (no X.c4m yet)       | Second run (X.c4m exists)                |
  | ------------------------- | ------------------------------ | ---------------------------------------- |
  | `c4sh cp project X.c4m:`  | project's contents at the root | `project/` inside X.c4m, beside them     |
  | `c4sh cp project/ X.c4m:` | project's contents at the root | the same: project's contents at the root |

  1.0.27 put the contents at the root both times. Write `project/` to
  mean the contents; it gives the same result on every run. The rule, in
  every direction (a c4m's folder to disk, into another c4m, a folder on
  disk into a c4m, and several destinations): a folder named without a
  trailing slash is copied as itself, so into a folder that exists it
  lands under its own name; named with one, its contents are copied, as
  BSD `cp` and `rsync` copy them (GNU `cp` ignores the slash); a
  destination that doesn't exist becomes the copy. Measured on 1.0.27:
  `c4sh cp T.c4m:a/b D/a/` wrote `D/a/f.txt` and `D/a/g.txt`, one level
  too high, exit 0, and so did `T.c4m:a/b D.c4m:a/` and `T/a/b D.c4m:a/`;
  `cp -R T/a/b D/a/` makes `D/a/b/`.

- ⚠ `c4sh cp SRC/ X.c4m: D/` (several destinations) copies SRC into
  X.c4m, as `c4sh cp SRC/ X.c4m:` does, keeping every entry the source
  doesn't name; the c4m it writes is the single-destination form's, byte
  for byte. Measured on 1.0.27: X.c4m was replaced by SRC's description,
  exit 0, silently, so every entry only X.c4m held was gone. A c4m
  destination that names a base (a message fragment), or that would take
  a file where it has a folder or the reverse, is refused before any
  destination is touched, exit 1; on 1.0.27 the fragment was written over,
  exit 0.

- With no content store configured, every c4sh command that needs one
  (cat, cp, pool, ingest) says once what c4 says: "no content store is
  configured; set C4_STORE, or run c4 id -s in a terminal". Run in a
  terminal, `c4 id -s` offers to make `~/.c4/store` and writes
  `~/.c4/config`, which c4sh reads. 1.0.27 said "add store to
  ~/.c4/config", and cat added a second piece of advice after it.

- `c4sh ingest` reads every c4m in the bundle before taking anything in,
  and a bundle holding one that names a base (a message fragment), or one
  that doesn't decode, is refused, exit 1, with no object copied into the
  store and no c4m copied here. 1.0.27 copied the objects and the c4m
  first, then printed the refusal ("nothing was changed") and "… ready".

- `c4sh rsync REMOTE:X.c4m DEST` fetches the c4m under a temporary name,
  reads it, and only then moves it into place: a refused c4m leaves
  nothing behind and writes over nothing. 1.0.27 left it at DEST, written
  over any file of that name, exit 1.

- `c4sh cp a b dir/` with plain files and no c4m named says to use the
  system `cp` ("… use the system cp (command cp a b dir/)"), exit 1,
  writing nothing; 1.0.27 said "multi-dest requires a directory source".

- ⚠ `c4sh cp X.c4m: DIR/` onto a folder that already exists behaves as
  `cp -R`: it writes what the c4m names and never removes what the c4m
  doesn't name. Measured on c4sh 1.0.27: DIR had `a`, `b` (`old-b`) and
  `extra`, and the c4m named `a` and `b` (`new-b`); DIR ended holding `a`
  and `b`, `extra` removed and `old-b` written over, neither kept even
  with a store configured, exit 0, silently. A file DIR had under a name
  the c4m doesn't give, with bytes the c4m wants elsewhere, was moved
  away; now it is copied and stays. To make a folder equal to a
  description, use `c4 patch X.c4m DIR/`.

- ⚠ `c4sh cp` keeps the bytes of a file it writes over. Before anything is
  written, each file the copy would write other bytes over, whose bytes
  are in none of the files the copy's source names (or which can't be
  read), is put in the store and read back. With no store configured to
  keep them, the copy is refused, exit 1, naming each: "c4sh: cp: D/b
  would be written over, and no store is configured to keep the bytes;
  set C4_STORE, or move it out of the way first; nothing was written". A
  file that can't be read can't be kept, and is refused with a store too.
  This holds for a folder (`cp X.c4m: D/`), one file (`cp X.c4m:b D/b`,
  `cp X.c4m:b D/`) and several destinations (`cp SRC/ X.c4m: D/ E/`;
  measured on 1.0.27, `old-b` written over in D and E, not kept, exit 0).
  With several destinations, each kept file is cleared before the copy;
  if the copy then fails, each cleared path is named with the C4 ID its
  old bytes are stored under ("… (c4 cat ID > D/b puts them back)").

- ⚠ `c4sh cp` with a c4m on either side read no flag and said nothing:
  on 1.0.27 `cp -n X.c4m: D/` wrote over and removed D's files, exit 0.
  Now it reads `-r`, `-R`, `-f`, `-P`, `-p`, `-a` and `-X`, each of which
  gives what no flag gives (`-p` and `-a` keep what a c4m holds: mode and
  modification time), and refuses every other flag and every long option
  before anything is done, exit 1, naming it: "c4sh: cp: -n is not
  supported in a copy involving a c4m file (cp reads only -r, -R, -f, -P,
  -p, -a and -X there); nothing was done". Combined letters are judged
  one by one, and `--` ends the flags. A copy with no c4m on either side
  goes to the system `cp` with its arguments as typed, as before.

## 1.0.27

- ⚠ `c4sh cp X.c4m: DIR/` where DIR holds a file at a name the c4m gives a
  folder, or a folder at a name it gives a file. Measured on the Homebrew
  c4sh 1.0.26: each such copy printed errors ("mkdir …: not a directory",
  "rename …: file exists") and exited 0, with DIR left half-copied (the
  rest of the c4m written, the file still where the folder belongs). For
  a c4m naming two or more entries, a folder in the way lost its contents,
  whether its name was the file's exactly or differed only as the volume
  folds names, by case (`X/` and `x`) or by Unicode normalization (NFC and
  NFD `café`). A c4m naming exactly one file took 1.0.26's single-file
  path instead: it printed "… is a directory", exited 0, and left the
  folder as it was. Now each is refused before anything is
  written, exit 1, with DIR as it was: "c4sh: cp: DIR/: sub: a file is
  there where the c4m has a folder; cp keeps no copy of what it would
  replace, so nothing was written", and the same for a folder where the
  c4m has a file. That is how `cp -R` treats both ("Not a directory", "Is
  a directory"). Names a volume folds are found as it folds them (#50).

- ⚠ `c4sh cp X.c4m: DIR/` into a folder holding a subfolder c4sh can't list
  removed DIR's other files, exit 0, silently (Homebrew c4sh 1.0.26: the
  file DIR held beside the unlistable folder was gone afterwards). Now it
  is refused, exit 1, with nothing written: "c4sh: cp: DIR/: failed to read
  directory …: permission denied; nothing was written" (#50).

- ⚠ `c4sh cp X.c4m: DIR/` copying a file DIR already holds to a new name,
  with the content in no store, didn't write it. On the Homebrew c4sh
  1.0.26 it printed "create DIR/b.txt: file does not exist" and exited 0,
  with `b.txt` never written. DIR is now read as a source of content
  ahead of the store, as `c4 patch` reads it, so `b.txt` is written. Moves,
  swaps and rotations of names DIR holds lose nothing with an empty store;
  content in neither DIR nor the store is still refused, with nothing
  written (#50).

- ⚠ `c4sh cp DIR/ X.c4m: COPY/`, a capture and a copy in one command, left
  out every symbolic link, exit 0, silently: on the Homebrew c4sh 1.0.26,
  a folder holding `a.txt` and `link -> a.txt` gave a COPY/ holding only
  `a.txt` and an X.c4m of one line. Now the link is copied and recorded
  (#50).

- ⚠ `c4sh cp X.c4m: DIR/` of a c4m carrying a folder by reference (its line
  and C4 ID, with no children listed, as `c4 cat` of a folder's listing
  writes it) built that folder empty, exit 0, on the Homebrew c4sh 1.0.26,
  with its listing in the store. Now the folder is built from its listing;
  with the listing in no store the copy is refused, exit 1, with nothing
  written (#50).

- A folder dated inside the epoch second is written `-` (null) by
  `c4sh cp DIR/ X.c4m:`. The Homebrew c4sh 1.0.26 wrote a folder dated
  0.5 s after the epoch as `1970-01-01T00:00:00Z`, and a folder dated
  exactly at the epoch with its newest file's time (`2021-01-01T00:00:00Z`
  over a file from 2021), as core 1.0.26's `c4 id` does. A folder's time is
  its own and is never taken from what it holds. The C4 IDs of the folders
  above such a folder change (#50).

- Not changed in this release: `c4sh cp X.c4m: DIR/` onto an existing
  folder still makes it equal the c4m, removing DIR's files that the c4m
  doesn't name, and keeps no copy of them (#50).

- ⚠ `cd` reported success when it failed, and entered a c4m c4sh can't
  read. Through 1.0.26 the shell function was `eval "$(command c4sh cd
  "$@")"`: when c4sh cd failed (`cd nope.c4m`, "not found"; `cd nope/`
  inside a c4m, "no such directory") it exited 1, but the eval of its
  empty output returned 0, so `cd X || …` carried on and a script under
  `set -e` didn't stop, in bash and zsh, with or without `set -u`
  (measured on the Homebrew c4sh 1.0.26). And `c4sh cd` entered a c4m that
  doesn't decode, or one naming a base, exit 0, after which every verb
  inside failed. Now the function returns c4sh's exit, and c4sh cd refuses
  both, exit 1, naming the file, with nothing entered. The PowerShell
  function is unchanged.

- ⚠ Every c4sh verb that rewrites a c4m (`mv`, `rm`, `mkdir`, `cp` into a
  c4m) left it at mode 0600, and replaced a read-only one. Measured on the
  Homebrew c4sh 1.0.26: a c4m at 0644 came back 0600 after `mv`, `mkdir`
  or `cp` into it, so an edit made a shared c4m unreadable to its group
  and others; a c4m c4sh created (`cp FILE new.c4m:`, `cp DIR/ new.c4m:`)
  was 0600 too; and a c4m at 0444 was replaced, exit 0, and came back
  0600. An edited c4m now keeps its own mode, a new one gets the mode a
  shell's `>` gives (0666 less the umask), and a c4m that can't be written
  is refused, exit 1, naming it, and left exactly as it was.

- README: with shell-init loaded, a `.c4m` file is a folder to `ls`,
  `cd` and `cat` alike, outside a c4m context too, so `cat X.c4m` is
  refused as `cat` of a folder is. The "What gets wrapped" table said that
  outside a context `cat` is your normal `cat`; it now says that column is
  for arguments that aren't c4m files, and that `command cat X.c4m` prints
  a c4m file's text.

- `cat X.c4m` names the way out: "c4sh: cat: X.c4m: is a c4m file, not a
  content file; `command cat` prints its text". For a NAME whose NAME.c4m
  exists: "c4sh: cat: NAME: NAME.c4m is a c4m file, not a content file;
  `command cat` prints its text". The name is never put inside the
  command.

- ⚠ `c4sh cp DIR/ X.c4m:` with something under DIR that can't be read
  reported success. Measured on 1.0.26 (x/a.txt readable, x/u.txt mode
  000): `c4sh cp x/ y.c4m:` printed "c4sh: cp: u.txt: open …: permission
  denied" and exited 0, and y.c4m left u.txt out.
  `c4sh cp x/ y.c4m: copy/` exited 0 silently, and
  neither copy/ nor y.c4m had u.txt; an unlistable folder and a link were
  left out the same way. A file the store refused (a read-only store)
  printed the error, exited 0 and wrote y.c4m empty. On the 1.0.27 line
  before this change, the single-destination form wrote u.txt as a null
  entry, exit 0, silently, and a store refusal left a y.c4m naming content
  the store lacked, exit 0. Now each form refuses as `c4 patch SRC/ DEST/`
  does: exit 2, naming what couldn't be read (the first five, then how many
  more), with nothing stored and no destination touched ("c4sh: cp: x/: 1
  file couldn't be read: u.txt; y.c4m is untouched"). The multi-destination
  form checks every file opens and every folder lists before it writes
  anything. A file that can't be stored leaves the c4m unwritten after the
  store pass ("… couldn't be stored as scanned …"). Links in the
  multi-destination form were still left out by core's
  `reconcile.Distribute` when this landed; with core's 1.0.27 line they
  are copied (see the entry for #50 above).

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
  nothing written (427937d). With content missing, a c4m naming several
  entries was already refused with exit 1; a write that failed was not
  (the `c4sh cp X.c4m: DIR/` entry for #16 below).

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

- ⚠ `c4sh mkdir` and `c4sh mv` inside a c4m wrote it wrongly, exit 0.
  Measured on the Homebrew c4sh 1.0.26, on a capture of
  `deliveries/v3/d.txt`, `scratch/`, `shots/010/comp.nk` and `README.md`:
  `mkdir deliveries/v4/` put `v4/` under `shots/` and left `deliveries/`
  with its old size and C4 ID; `mv shots/010/comp.nk deliveries/v3/`
  changed nothing; `mv shots/010/ archive/` left `shots/` with the size
  and C4 ID it had while it still held `010/`. Now `v4/` goes under
  `deliveries/`, the file moves, and every folder above an edit is
  re-derived (`shots/` becomes the empty folder, size 0) (#5).

- ⚠ `c4sh cp X.c4m:DIR/ DEST/` of a folder holding exactly one file, into
  a DEST/ that didn't exist yet, wrote nothing and exited 0. On 1.0.26,
  `cp p.c4m:shots/010/ ./workspace/`, with the content in the store,
  printed "open ./workspace/: is a directory" and left a new, empty
  `workspace/` (into a `workspace/` that already existed, the file was
  written). The file is now written into the folder either way (#5).

- ⚠ A pool bundle's `extract.sh`, run with no argument, wrote into a
  folder named with literal quotes (`'p'` for `p.c4m`), failed on the file
  at the c4m's root, and still ended "Done." with exit 0 (1.0.26). It now
  writes into `p`, creates it first, and any failed write makes it exit 1
  with "Done, with errors." (#5).

- ⚠ `c4sh rm FILE` inside a c4m left every folder above the file with its
  old size and C4 ID. On 1.0.26, `rm shots/010/comp.nk` at the c4m's root
  left `010/` at 138 and `shots/` at 270, their values before the removal;
  and `rm X.c4m:shots/010/comp.nk` (a `c4m:path` argument) removed
  nothing, printed nothing and exited 1. Both forms now remove the file
  and re-derive the folders above it (`010/` size 0 with the empty
  listing's C4 ID, `shots/` 130) (#8).

- ⚠ `c4sh cp` into an existing c4m left the folders it wrote into stale,
  and a new c4m's folders without sizes or C4 IDs, exit 0. On 1.0.26, `cp
  p.c4m:shots/ delivery.c4m:shots/`, into a delivery.c4m already holding
  `shots/090/`, kept `shots/` at 264 with its old C4 ID (core's 1.0.27
  normaliser corrects it to 534); `cp p.c4m:deliveries/v3/
  d2.c4m:out/new/` into a new c4m wrote `out/` and `new/` with the time
  the command ran, a null size and a null C4 ID. Each folder above what is
  copied now carries the size and C4 ID of what it holds (#8).

- ⚠ `c4sh pool` counted a folder's C4 ID as a missing object, so a bundle
  with every file's content exited 1. On 1.0.26, `pool p.c4m bundle/`
  printed "7 objects copied, 0 skipped, 1 missing"; the missing one was
  the empty folder `scratch/`. Pool now counts only the content the c4m
  names: "3 objects copied, 0 skipped, 0 missing", exit 0 (#8).

- ⚠ A `cat` alias defined before `eval "$(c4sh shell-init)"` broke `cat`
  outside a c4m. On 1.0.26, for `cat f.txt` (lines `one` and `two`): in
  zsh, `alias cat="head -n 1"` gave "(eval):1: unmatched '", `alias
  cat=rev` gave "(eval):1: command not found: f.txt", and `alias cat="sed
  -e 's/o/0/'"` printed nothing; in bash that last alias stopped the
  script with "unexpected EOF while looking for matching `''". Each alias
  now runs as it did before shell-init (`one`; `eno`, `owt`; `0ne`, `tw0`)
  (#10).

- ⚠ `c4sh pool` of a c4m holding a folded range bundled none of the
  range's frames and reported the bundle complete. On 1.0.26,
  `shot/f.[0001-0003].exr` with every frame in the store gave "3 objects
  copied, 0 skipped, 0 missing", exit 0, and no frame in the bundle. Pool
  now bundles each frame the range's ID list names (#12).

- In a zsh that hasn't run compinit, `eval "$(c4sh shell-init)"` printed
  "(eval):116: command not found: compdef" on every shell start (exit 127
  on 1.0.26). It now loads silently, and registers completion only where
  compdef exists (#12).

- ⚠ `c4sh cp DIR/ X.c4m:` dropped every symbolic link from the capture but
  kept the folder sizes and C4 IDs that counted them, so the c4m described
  no tree that exists. On 1.0.26, a tree holding `a/ln -> file` and `top
  -> a` was captured with no link line, and `a/` with the size and C4 ID
  that `c4 id` gives it with its link. The capture now equals `c4 id` of
  the tree, links included. `c4sh cp DIR/ X.c4m: copy/`, a capture and a
  copy in one command, wrote every folder with a null C4 ID (5 of 5 on the
  tree above); each is now derived from what it holds (#14).

- ⚠ `c4sh cp X.c4m: DIR/` exited 0 when it couldn't write what the c4m
  names. On 1.0.26, into a read-only `ro/` with all the content in the
  store, it printed eight "permission denied" lines and exited 0, having
  written nothing. A write error now makes it exit 1; into `ro/` it stops
  before writing anything, naming the folder (#16).

- ⚠ `c4sh cp X.c4m: OTHER.c4m:` dropped each folded range's inline ID
  list, and with it the frames' C4 IDs. On 1.0.26, core's
  `range-data-vector/folded.c4m`, two ranges with their lists inline, was
  copied with neither list. The copy now keeps every list (#28).

- ⚠ A pool bundle's `extract.sh` didn't write a folded range's frames. On
  1.0.26 it wrote one file named after the range expression,
  `f.[0001-0003].exr`, holding the range's 270-byte ID list, and ended
  "Done." with exit 0. It now writes `f.0001.exr` to `f.0003.exr`, each
  with its own content (#30).

- Built on core release/1.0.27 eb66e1e, as a pseudo-version; the suite
  release moves it to v1.0.27.
