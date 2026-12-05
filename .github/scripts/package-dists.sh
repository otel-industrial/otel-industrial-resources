#!/bin/sh
# Packages built collector distributions as
# otel-industrial-collector/manifests/dist/<name>_<version>_<goos>_<goarch>.tar.gz,
# each holding:
#   <name>                the binary
#   LICENSE               this repo's license
#   THIRD_PARTY_NOTICES/  the license and notice files of every third-party
#                         module linked into the binary and of Go, copied
#                         verbatim, with index.txt listing module, version,
#                         licenses and source
# The license gate runs first, so a distribution that fails it is not
# packaged. Each tarball is then checked with check-dist-tarball.sh.
#
#   package-dists.sh <version> [dist...]   # manifest names; default all
#
# Env: GOOS, GOARCH    the build's target (default: the host's)
#      CGO_ENABLED     default 0, as release.yml builds
#      THIRD_PARTY_NOTICES_TOOL  a prebuilt tool; built from internal/tools if unset.
set -eu
if [ $# -lt 1 ]; then
  echo "usage: $0 <version> [dist...]" >&2
  exit 2
fi
version=$1
shift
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
goos=$(go env GOOS)
goarch=$(go env GOARCH)

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
tool=$(notices_tool "$tmp")
# check-dist-tarball.sh uses the same tool.
THIRD_PARTY_NOTICES_TOOL=$tool
export THIRD_PARTY_NOTICES_TOOL

mkdir -p dist
for d in "$@"; do
  name=$(dist_field "$d.yaml" name)
  out=$(dist_field "$d.yaml" output_path)
  tags=$(dist_field "$d.yaml" build_tags)
  if [ ! -x "$out/$name" ]; then
    echo "$d: no binary at $out/$name; build the distribution first" >&2
    exit 1
  fi
  stage=$tmp/$d
  mkdir "$stage"
  cp "$out/$name" "$root/LICENSE" "$stage/"
  "$tool" -dir "$out" -tags "$tags" -first-party "$first_party" \
    -out "$stage/THIRD_PARTY_NOTICES" -title "$name $version $goos/$goarch"
  tarball=dist/${name}_${version}_${goos}_${goarch}.tar.gz
  tar -czf "$tarball" -C "$stage" "$name" LICENSE THIRD_PARTY_NOTICES
  sh "$root/.github/scripts/check-dist-tarball.sh" "$tarball" "$out" "$tags"
done
