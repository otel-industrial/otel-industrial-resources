#!/bin/sh
# Fails when a README points to a release other than the version in
# versions.yaml. prepare-release updates the READMEs listed in RELEASE_READMES
# in the Makefile; this catches one of them edited by hand. A README that
# links to a release must be on that list to be updated and checked.
# Usage: check-readme-versions.sh README.md [README.md ...]
set -u
cd "$(git rev-parse --show-toplevel)" || exit 1

repo=github.com/otel-industrial/otel-industrial-resources
version=v$(sed -n 's/^    version: v//p' versions.yaml)
semver='v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?'
fail=0

for f in "$@"; do
  [ -f "$f" ] || { echo "$f: not found"; fail=1; continue; }
  # Release links, gomod lines for this repo's modules, and module tags such
  # as otel-industrial-collector/industrialscraper/v0.1.0.
  while IFS= read -r hit; do
    [ -n "$hit" ] || continue
    line=${hit%%:*}
    found=$(printf '%s\n' "${hit#*:}" | grep -oE "$semver" | tail -n 1)
    [ "$found" = "$version" ] && continue
    echo "$f:$line: points to $found, but versions.yaml is at $version"
    fail=1
  done <<EOF
$(grep -noE "$repo/releases/tag/$semver|gomod: $repo/[^ ]+ $semver|otel-industrial-collector/([a-z0-9]+/)+$semver" "$f")
EOF
done

[ "$fail" -eq 0 ] || echo "Run make prepare-release, or update the READMEs above by hand."
exit "$fail"
