#!/bin/sh
# Writes an SPDX JSON SBOM for each release tarball, next to it, as
# <tarball>.sbom.spdx.json. syft catalogs the Go modules recorded in the
# binary's build info.
#
#   sbom.sh <tarball>...
#
# Env: SYFT  the syft binary (default: syft on PATH). release.yml installs a
#            checksum-pinned release.
set -eu
if [ $# -eq 0 ]; then
  echo "usage: $0 <tarball>..." >&2
  exit 2
fi
syft=${SYFT:-syft}
for t in "$@"; do
  "$syft" scan "file:$t" --quiet --output "spdx-json=$t.sbom.spdx.json"
  echo "$t.sbom.spdx.json"
done
