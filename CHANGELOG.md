# Changelog

## Unreleased

### Added
- Release archives carry `LICENSE` and `THIRD-PARTY-NOTICES.txt`, the licence texts of the Go modules in the binary.

## 0.5.1

### Added
- Releases carry a `SHA256SUMS` file, and `oops update` installs a download only when it matches.

### Fixed
- `oops update` failed on Linux with "text file busy". The new binary is now written next to the old one and renamed over
  it, so an interrupted update leaves the old one whole. Up to 0.5.0 on Linux, install this version by hand once.
- `oops update` compared versions as text and would not have offered 0.10.0 to 0.9.0.
- Stored content and restored files are flushed to disk before they are renamed into place, so a power cut does not leave a
  version whose content is empty.
- Content is checked against its hash when it is read: a damaged version is an error instead of being restored, and saving
  the same content again repairs it.

## 0.5.0

### Added
- `tag` adds metadata to an existing version (the latest by default) and makes it a saved version, so `prune` keeps it.
- `find --where key=value` lists the versions in the store that carry the metadata.
- `rewind --where key=value` puts every file back to the version that carries it, in one call: all affected histories are
  locked for the whole call, each file's unsaved changes are kept as a saved version first, and a failure stops it with a
  report of what came back and what did not. `--pick earliest|latest` chooses when a file has several; `--dry-run` shows
  what would go back. New exit codes: 8 (`ambiguous`), 9 (stopped).

## 0.4.0

### Breaking
- New store format: plain content files and a JSON index per file, instead of one Git repository per
  file. 0.3 stores (`.oops/<name>.git`) are not read.
- Every command takes the file it acts on (`oops save notes.md "message"`, `oops back notes.md 2`).

### Added
- Any number of versioned files per folder or store.
- `--json` on every command, and documented exit codes.
- `--store <dir>` / `OOPS_STORE` to keep versions anywhere.
- Saved vs automatic versions (`--auto`), `--actor`, and `--meta key=value` with `history --where`.
- `prune --max-age / --max-size / --dry-run`; saved versions and each file's newest version are never removed by age.
- `cat` (print or write a version), `mv` (move a file with its versions).
- `back` keeps unsaved changes as a saved version before going back (never removed by `prune`).
- A local store records files relative to its folder: renaming or moving the folder keeps its versions.
- Safe concurrent use of one store (per-file lock, `--lock-timeout`).
- `OOPS_NO_UPDATE` makes `oops update` refuse to replace a bundled binary.

### Fixed
- Failures exited with code 0.
- Two versioned files in one folder made `save`, `back`, `history` and `now` unusable.
- Long UTF-8 text is no longer shown as binary in `changes`.
- Text in a legacy encoding (CP949, Shift-JIS, Latin-1) is no longer shown as binary: like git, only a NUL byte makes a file binary.
- A version list left empty (an interrupted write, a hand edit) reads as "not versioned yet" instead of crashing `back` and `changes`.
- `files` and `prune` report a history whose index cannot be read, instead of skipping it silently.
- `prune` reports only the removals it applied; a prune stopped by a lock timeout no longer overstates them.
- Size pruning no longer removes an automatic version whose content a saved version also keeps (it freed nothing).
- Removing a history (`done`, `gc`, a prune that empties a file) happens entirely under the file's lock, index first: another process never reads an index whose content is gone, and a save that starts right after is never deleted.
- `mv` keeps both histories locked for the whole move and never renames a history directory, so a save during a move cannot land in the old location; a failed move leaves the old history complete.
- The index is flushed to disk before it replaces the old one.
- On Windows, `mv r.txt R.txt` renames the file and keeps its versions (both names share one history).
- `--version --json` prints `{"version": …}`.

### Removed
- The go-git dependency (the Windows binary is about 30% smaller).
