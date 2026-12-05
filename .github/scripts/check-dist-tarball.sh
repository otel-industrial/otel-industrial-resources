#!/bin/sh
# Checks that a release tarball holds exactly the binary and the notices its
# third-party code requires, nothing missing and nothing extra:
#   - the binary, named after the tarball's prefix, the repo LICENSE,
#     identical to the one in this checkout, and THIRD_PARTY_NOTICES/;
#   - in THIRD_PARTY_NOTICES/, index.txt with one entry per linked module and
#     for Go, and no others, with a source URL for MPL-2.0 and EPL-2.0;
#   - Go's license and notice files (LICENSE, PATENTS), as go@<version>/,
#     identical to those in $(go env GOROOT);
#   - every license and notice file of the linked packages, byte for byte.
#     They are found here independently of the tool that wrote the notices:
#     the license and notice file names, and every file of a LICENSES/
#     directory, in each linked package's directory and its parents up to
#     the module root;
#   - the files license exceptions generate (license headers, license texts,
#     a note), which are not copied from a module: THIRD_PARTY_NOTICES/
#     generated.sha256 must be what `thirdpartynotices -generated` derives
#     from the source, and each file listed must match its SHA-256. A linked
#     module with no license file of its own must have generated files.
#
# The linked modules come from `go list -deps` on the distribution's
# OCB-generated source, with GOOS, GOARCH, CGO_ENABLED and GOFLAGS taken from
# the environment, so run it with the same settings and build tags as the
# build.
#
# SHA-256 comes from sha256sum (GNU coreutils, busybox) or, where that is
# missing, openssl dgst (macOS, the BSDs). NOTICES_SHA256=sha256sum or
# NOTICES_SHA256=openssl forces one, to test each.
#
#   check-dist-tarball.sh <tarball> <generated-source-dir> [build-tags]
set -eu
if [ $# -lt 2 ] || [ $# -gt 3 ]; then
  echo "usage: $0 <tarball> <generated-source-dir> [build-tags]" >&2
  exit 2
fi
tarball=$1
src=$2
tags=${3:-}
root=$(cd "$(dirname "$0")/../.." && pwd)
# shellcheck source=notices-common.sh
. "$root/.github/scripts/notices-common.sh"

base=$(basename "$tarball")
name=${base%%_*}
# The tarball goes into its own directory, apart from this script's files.
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
x=$tmp/x
mkdir "$x"
tar -xzf "$tarball" -C "$x"

fail=0
problem() {
  echo "$base: $*"
  fail=1
}

case "${NOTICES_SHA256:-}" in
  '')
    if command -v sha256sum >/dev/null 2>&1; then
      NOTICES_SHA256=sha256sum
    elif command -v openssl >/dev/null 2>&1; then
      NOTICES_SHA256=openssl
    else
      echo "$0: needs sha256sum or openssl" >&2
      exit 2
    fi
    ;;
  sha256sum | openssl) ;;
  *)
    echo "$0: NOTICES_SHA256 must be sha256sum or openssl" >&2
    exit 2
    ;;
esac
sha256() {
  if [ "$NOTICES_SHA256" = sha256sum ]; then
    sha256sum <"$1" | cut -d ' ' -f 1
  else
    # "SHA2-256(stdin)= <hex>", "SHA256(stdin)= <hex>" or "(stdin)= <hex>".
    openssl dgst -sha256 <"$1" | sed 's/^.*= *//'
  fi
}

# Exactly the binary, LICENSE and THIRD_PARTY_NOTICES/ at the top.
if [ ! -f "$x/$name" ] || [ ! -x "$x/$name" ]; then
  problem "missing executable $name"
fi
if [ ! -f "$x/LICENSE" ]; then
  problem "missing LICENSE"
elif ! cmp -s "$x/LICENSE" "$root/LICENSE"; then
  problem "LICENSE differs from the repo LICENSE"
fi
for f in "$x"/* "$x"/.*; do
  n=${f##*/}
  case "$n" in . | .. | "$name" | LICENSE | THIRD_PARTY_NOTICES) continue ;; esac
  [ -e "$f" ] || [ -L "$f" ] || continue
  problem "unexpected $n"
done

notices=$x/THIRD_PARTY_NOTICES
index=$notices/index.txt
if [ ! -d "$notices" ]; then
  problem "missing THIRD_PARTY_NOTICES/"
  exit 1
fi
if [ ! -f "$index" ]; then
  problem "missing THIRD_PARTY_NOTICES/index.txt"
  exit 1
fi

# The file names thirdpartynotices treats as license or notice files: LICENSE,
# LICENCE, LICENSES, UNLICENSE, COPYING, NOTICE, PATENTS, COPYRIGHT, EULA and
# TERMS, alone or with a suffix, and *-LICENSE style names, but not source
# files.
l='[Ll][Ii][Cc][Ee][Nn][CcSs][Ee]'
is_notice_file() {
  # The patterns are globs on purpose.
  # shellcheck disable=SC2254
  case "$1" in
    *.[Gg][Oo] | *.[Ss] | *.[Cc] | *.[Hh] | *.[Cc][Cc] | *.[Cc][Pp][Pp] | *.[Pp][Rr][Oo][Tt][Oo] | *.[Ss][Hh] | \
      *.[Pp][Yy] | *.[Jj][Ss] | *.[Tt][Ss] | *.[Jj][Ss][Oo][Nn] | *.[Yy][Aa][Mm][Ll] | *.[Yy][Mm][Ll] | \
      *.[Hh][Tt][Mm][Ll] | *.[Tt][Mm][Pp][Ll] | *.[Tt][Pp][Ll])
      return 1
      ;;
    ${l} | ${l}[Ss] | ${l}[-._]* | ${l}[Ss][-._]* | [Uu][Nn]${l} | [Uu][Nn]${l}[Ss] | [Uu][Nn]${l}[-._]* | [Uu][Nn]${l}[Ss][-._]* | \
      [Cc][Oo][Pp][Yy][Ii][Nn][Gg] | [Cc][Oo][Pp][Yy][Ii][Nn][Gg][-._]* | \
      ?*[-_]${l} | ?*[-_]${l}[Ss] | ?*[-_]${l}[-._]* | ?*[-_]${l}[Ss][-._]* | \
      [Nn][Oo][Tt][Ii][Cc][Ee] | [Nn][Oo][Tt][Ii][Cc][Ee][-._]* | [Pp][Aa][Tt][Ee][Nn][Tt][Ss] | [Pp][Aa][Tt][Ee][Nn][Tt][Ss][-._]* | \
      [Cc][Oo][Pp][Yy][Rr][Ii][Gg][Hh][Tt] | [Cc][Oo][Pp][Yy][Rr][Ii][Gg][Hh][Tt][-._]* | [Ee][Uu][Ll][Aa] | [Ee][Uu][Ll][Aa][-._]* | \
      [Tt][Ee][Rr][Mm][Ss] | [Tt][Ee][Rr][Mm][Ss][-._]*)
      return 0
      ;;
  esac
  return 1
}

# go list runs into a file, so that its failure is not lost in a pipe.
golist() {
  if ! (cd "$src" && go list -deps -tags "$tags" -f "$1" .) >"$2"; then
    problem "go list failed in $src"
    exit 1
  fi
}

# One "<path> <version>" line per linked third-party module, naming the code
# actually linked: a module replaced by another module version is listed as
# the replacement, and one replaced by a local directory as version "local".
golist '{{with .Module}}{{if not .Main}}{{.Path}} {{with .Replace}}{{if .Version}}{{.Path}} {{.Version}}{{else}}{{$.Module.Path}} local{{end}}{{else}}{{.Path}} {{.Version}}{{end}}{{end}}{{end}}' "$tmp/mods.list"
sort -u "$tmp/mods.list" >"$tmp/mods"
[ -s "$tmp/mods" ] || problem "go list found no linked modules in $src"

# "<path> <version>" for every entry index.txt should have: Go, and every
# linked third-party module.
if ! gover=$(cd "$src" && go env GOVERSION) || [ -z "$gover" ]; then
  problem "go env GOVERSION failed in $src"
  exit 1
fi
if ! goroot=$(cd "$src" && go env GOROOT) || [ -z "$goroot" ]; then
  problem "go env GOROOT failed in $src"
  exit 1
fi
{
  echo "go $gover"
  while read -r orig path version; do
    [ -n "$orig" ] || continue
    case "$orig" in "$first_party"*) continue ;; esac
    echo "$path $version"
  done <"$tmp/mods"
} | sort -u >"$tmp/entries.want"
grep -v '^#' "$index" | awk -F '\t' 'NF { print $1 " " $2 }' | sort >"$tmp/entries.got"
uniq -d "$tmp/entries.got" | while read -r path version; do
  echo "$base: index.txt lists $path $version more than once"
done | tee "$tmp/index.problems"
comm -23 "$tmp/entries.want" "$tmp/entries.got" | while read -r path version; do
  echo "$base: index.txt has no entry for $path $version"
done | tee -a "$tmp/index.problems"
sort -u "$tmp/entries.got" | comm -13 "$tmp/entries.want" - | while read -r path version; do
  echo "$base: index.txt has an entry for $path $version, which is not linked"
done | tee -a "$tmp/index.problems"
[ -s "$tmp/index.problems" ] && fail=1

# MPL-2.0 and EPL-2.0 section 3.2: say where the source of the linked version
# is.
awk -F '\t' '!/^#/ && ($3 ~ /MPL-2\.0|EPL-2\.0/) && $4 == "" { print $1 " " $2 }' "$index" | while read -r path version; do
  echo "$base: index.txt has no source URL for $path $version, whose license requires one"
  echo fail >"$tmp/srcfail"
done
[ -f "$tmp/srcfail" ] && fail=1

# "<module>@<version>|<module dir>|<dir>" for each linked package's directory
# and its parents up to the module root, once each.
golist '{{with .Module}}{{if not .Main}}{{.Path}}|{{with .Replace}}{{if .Version}}{{.Path}}@{{.Version}}{{else}}{{$.Module.Path}}@local{{end}}|{{.Dir}}{{else}}{{.Path}}@{{.Version}}|{{.Dir}}{{end}}|{{$.Dir}}{{end}}{{end}}' "$tmp/dirs.list"
while IFS='|' read -r orig key moddir d; do
  [ -n "$orig" ] || continue
  case "$orig" in "$first_party"*) continue ;; esac
  while :; do
    printf '%s|%s|%s\n' "$key" "$moddir" "$d"
    [ "$d" = "$moddir" ] && break
    case "$d" in "$moddir"/*) d=${d%/*} ;; *) break ;; esac
  done
done <"$tmp/dirs.list" | sort -u >"$tmp/dirs"
# Go's files come from the GOROOT directory alone.
printf 'go@%s|%s|%s\n' "$gover" "$goroot" "$goroot" >>"$tmp/dirs"

# "<module>@<version>|<module dir>|<file relative to the module dir>" for every
# license and notice file in those directories.
while IFS='|' read -r key moddir d; do
  [ -n "$key" ] || continue
  for f in "$d"/*; do
    n=${f##*/}
    if [ -d "$f" ]; then
      case "$n" in
        [Ll][Ii][Cc][Ee][Nn][Ss][Ee][Ss])
          for g in "$f"/*; do
            [ -f "$g" ] && printf '%s|%s|%s\n' "$key" "$moddir" "${g#"$moddir"/}"
          done
          ;;
      esac
    elif [ -f "$f" ] && is_notice_file "$n"; then
      printf '%s|%s|%s\n' "$key" "$moddir" "${f#"$moddir"/}"
    fi
  done
done <"$tmp/dirs" >"$tmp/expected"

grep -q "^go@$gover|.*|LICENSE\$" "$tmp/expected" || problem "no LICENSE in $goroot"
while IFS='|' read -r key moddir rel; do
  [ -n "$key" ] || continue
  if [ ! -f "$notices/$key/$rel" ]; then
    problem "missing THIRD_PARTY_NOTICES/$key/$rel"
  elif ! cmp -s "$notices/$key/$rel" "$moddir/$rel"; then
    problem "THIRD_PARTY_NOTICES/$key/$rel differs from its source, $moddir/$rel"
  fi
done <"$tmp/expected"

# Files that exceptions generate. thirdpartynotices, which holds the
# exceptions, derives the list from the source.
tool=$(notices_tool "$tmp")
want=$tmp/generated.sha256
if ! (cd "$src" && "$tool" -dir . -tags "$tags" -first-party "$first_party" -generated) >"$want"; then
  problem "thirdpartynotices -generated failed"
fi
manifest=$notices/generated.sha256
if [ ! -f "$manifest" ]; then
  problem "missing THIRD_PARTY_NOTICES/generated.sha256"
elif ! cmp -s "$manifest" "$want"; then
  problem "THIRD_PARTY_NOTICES/generated.sha256 differs from the files the exceptions generate"
fi
while read -r sum path; do
  [ -n "$sum" ] || continue
  if [ ! -f "$notices/$path" ]; then
    problem "missing THIRD_PARTY_NOTICES/$path"
  elif [ "$(sha256 "$notices/$path")" != "$sum" ]; then
    problem "THIRD_PARTY_NOTICES/$path does not match its SHA-256"
  fi
done <"$want"

# Fail closed: a linked module with no license file of its own ships only
# under an exception, so it must have generated files.
cut -d '|' -f 1 "$tmp/dirs" | sort -u >"$tmp/keys"
cut -d '|' -f 1 "$tmp/expected" | sort -u >"$tmp/haslicense"
comm -23 "$tmp/keys" "$tmp/haslicense" | while read -r key; do
  [ -n "$key" ] || continue
  if ! awk -v k="$key" 'index($2, k "/") == 1 { found = 1 } END { exit !found }' "$want"; then
    echo "$base: THIRD_PARTY_NOTICES/$key has no license file and no generated notices"
    echo fail >"$tmp/genfail"
  fi
done
[ -f "$tmp/genfail" ] && fail=1

# Nothing else: THIRD_PARTY_NOTICES/ holds exactly index.txt,
# generated.sha256, the expected files and the generated ones.
{
  echo index.txt
  echo generated.sha256
  awk -F '|' '{ print $1 "/" $3 }' "$tmp/expected"
  awk '{ print $2 }' "$want"
} | sort -u >"$tmp/files.want"
(cd "$notices" && find . ! -type d) | sed 's|^\./||' | sort >"$tmp/files.got"
comm -13 "$tmp/files.want" "$tmp/files.got" | while IFS= read -r f; do
  echo "$base: unexpected THIRD_PARTY_NOTICES/$f"
  echo fail >"$tmp/extrafail"
done
# and only the directories those files are in, so no empty ones.
awk -F / '{ d = $1; for (i = 2; i <= NF; i++) { print d; d = d "/" $i } }' "$tmp/files.want" | sort -u >"$tmp/dirs.want"
(cd "$notices" && find . -type d ! -name .) | sed 's|^\./||' | sort >"$tmp/dirs.got"
comm -13 "$tmp/dirs.want" "$tmp/dirs.got" | while IFS= read -r d; do
  echo "$base: unexpected directory THIRD_PARTY_NOTICES/$d/"
  echo fail >"$tmp/extrafail"
done
[ -f "$tmp/extrafail" ] && fail=1

[ "$fail" -eq 0 ] && echo "$base: ok"
exit $fail
