# Shared by license-check.sh, package-dists.sh and check-dist-tarball.sh;
# source it after setting root to the repo root.
# shellcheck shell=sh disable=SC2034,SC2154

# In-repo modules are first-party: the repo LICENSE, at the top of every
# tarball, covers them.
first_party=github.com/otel-industrial/otel-industrial-resources/

# dist_field <manifest> <key> prints a scalar from the manifest's dist: block,
# without quotes or a trailing comment.
dist_field() {
  sed -n "/^dist:/,/^[^[:space:]#]/s/^  $2:[[:space:]]*//p" "$1" |
    sed -e 's/[[:space:]]#.*$//' -e 's/[[:space:]]*$//' -e 's/^"\(.*\)"$/\1/' -e "s/^'\(.*\)'$/\1/" |
    head -n 1
}

# notices_tool <dir> prints the path of the thirdpartynotices binary: the one
# in THIRD_PARTY_NOTICES_TOOL, or one built into <dir> for the host, whatever
# GOOS and GOARCH the caller set for the distribution.
notices_tool() {
  if [ -n "${THIRD_PARTY_NOTICES_TOOL:-}" ]; then
    echo "$THIRD_PARTY_NOTICES_TOOL"
    return
  fi
  GOOS='' GOARCH='' CGO_ENABLED='' go -C "$root/internal/tools" build -o "$1/thirdpartynotices" ./thirdpartynotices >&2 || return 1
  echo "$1/thirdpartynotices"
}
