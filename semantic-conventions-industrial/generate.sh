#!/usr/bin/env bash
# Generates the docs from the registry in model/ with OpenTelemetry Weaver, run
# from its container image: the pages in docs/registry/, and the definitions
# between the weaver markers in the other pages in docs/.
#
#   bash generate.sh                     # Docker
#   CONTAINER=podman bash generate.sh    # Podman

set -euo pipefail
cd "$(dirname "$0")"

. ./versions.env
ENGINE="${CONTAINER:-docker}"

# Write the output as the current user.
USER_ARGS=(--user "$(id -u):$(id -g)")
if [[ "$("$ENGINE" --version)" == *podman* ]]; then
  USER_ARGS=(--userns keep-id)
fi

weaver() {
  "$ENGINE" run --rm "${USER_ARGS[@]}" -e HOME=/tmp \
    -v "$PWD:/work" -w /work \
    "docker.io/otel/weaver:$WEAVER_VERSION" "$@"
}

ARGS=(
  --registry model --v2
  --templates "https://github.com/open-telemetry/opentelemetry-weaver-packages.git@$WEAVER_PACKAGES_REF[templates/docs]"
  --param registry_base_url=/semantic-conventions-industrial/docs/registry
)

# Weaver does not delete the pages of removed namespaces.
rm -rf docs/registry
# The hw namespace holds only the imported core metrics, without the industrial
# attributes. docs/core-metrics.md has them with those attributes.
weaver registry generate "${ARGS[@]}" \
  --param 'exclude_root_namespace=["hw"]' markdown docs/registry
weaver registry update-markdown "${ARGS[@]}" --target markdown docs
