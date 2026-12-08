#!/usr/bin/env bash
# Installs the package with its test dependencies in a local virtual
# environment (.venv) and runs the tests. Needs Python 3.10 or later;
# set PYTHON to use a specific interpreter, e.g. PYTHON=python3.12.
set -euo pipefail
cd "$(dirname "$0")"
PYTHON="${PYTHON:-python3}"
"$PYTHON" -m venv .venv
.venv/bin/pip install --quiet --upgrade pip
.venv/bin/pip install --quiet -e ".[test]"
.venv/bin/pytest -q tests
