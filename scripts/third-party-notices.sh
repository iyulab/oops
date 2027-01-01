#!/bin/sh
# Writes the licence texts of everything compiled into the oops binary for the current GOOS/GOARCH: the Go runtime and
# standard library, and each module the build really links. Fails when a module has no licence file.
# Usage: scripts/third-party-notices.sh <output file>
set -eu

out=${1:?usage: third-party-notices.sh <output file>}
cd "$(dirname "$0")/.."
go mod download

# Licence and notice files of one directory, printed one after another.
texts() {
  found=
  for file in "$1"/LICENSE* "$1"/LICENCE* "$1"/COPYING* "$1"/NOTICE*; do
    [ -f "$file" ] || continue
    case ${file##*/} in NOTICE*) ;; *) found=1 ;; esac
    printf '\n'
    cat "$file"
  done
  if [ -z "$found" ]; then
    echo "no licence file in $1" >&2
    return 1
  fi
}

rule='--------------------------------------------------------------------------------'
# Assigned on their own: a failure inside a pipeline or a nested substitution would not stop the script.
modules=$(go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}{{end}}' .)
modules=$(printf '%s\n' "$modules" | sort -u | sed '/^$/d')
goroot=$(go env GOROOT)
goversion=$(go env GOVERSION)
runtime=$(texts "$goroot")

{
  echo 'This program contains the following third-party software.'
  printf '\n%s\nGo runtime and standard library %s\n%s\n' "$rule" "$goversion" "$runtime"
} > "$out.tmp"

while IFS='|' read -r path version dir; do
  [ -n "$path" ] || continue
  text=$(texts "$dir")
  printf '\n%s\n%s %s\n%s\n' "$rule" "$path" "$version" "$text" >> "$out.tmp"
done <<LIST
$modules
LIST

mv "$out.tmp" "$out"
