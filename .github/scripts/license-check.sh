#!/bin/sh
# License gate for the collector distributions. Fails if any third-party module
# linked into a distribution has no license file, has a license that cannot be
# identified, or has a license outside the allow-list in
# internal/tools/thirdpartynotices/allowlist.go. It reads the generated source
# in each manifest's output_path, so run `make` (or the builder with
# --skip-compilation) in otel-industrial-collector/manifests first.
#
#   license-check.sh [dist...]     # manifest names without .yaml; default all
#
# Env: PLATFORMS    GOOS/GOARCH pairs to check, space-separated (default: the
#                   host's). release.yml builds linux/amd64 and linux/arm64.
#      CGO_ENABLED  default 0, as release.yml builds.
#      THIRD_PARTY_NOTICES_TOOL  a prebuilt tool; built from internal/tools if unset.
set -eu
root=$(cd "$(dirname "$0")/../.." && pwd)
# shellcheck source=notices-common.sh
. "$root/.github/scripts/notices-common.sh"
: "${CGO_ENABLED:=0}"
export CGO_ENABLED

cd "$root/otel-industrial-collector/manifests"
if [ $# -eq 0 ]; then
  for f in *.yaml; do
    set -- "$@" "$(basename "$f" .yaml)"
  done
fi
platforms=${PLATFORMS:-$(go env GOOS)/$(go env GOARCH)}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
tool=$(notices_tool "$tmp")

fail=0
for d in "$@"; do
  out=$(dist_field "$d.yaml" output_path)
  tags=$(dist_field "$d.yaml" build_tags)
  if [ ! -f "$out/go.mod" ]; then
    echo "$d: no generated source in $out; build the distribution first"
    fail=1
    continue
  fi
  for p in $platforms; do
    GOOS=${p%/*} GOARCH=${p#*/} "$tool" -dir "$out" -tags "$tags" -first-party "$first_party" -title "$d $p" || fail=1
  done
done
exit $fail
