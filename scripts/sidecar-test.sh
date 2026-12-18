#!/usr/bin/env bash
# Tests of the align sidecar's own logic (sidecar/align/test_*.py), a step of `ship check`. They import no ML package:
# pytest and langdetect (the image's pin) are all they need. The venv lives in the git dir, never in the tree, and is
# rebuilt only when the Python or a pin changes.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."
# Before the next cd: a hook may export a relative GIT_DIR.
venv="$(git rev-parse --absolute-git-dir)/sidecar-test-venv"
cd sidecar/align

PYTEST=pytest==8.4.2
langdetect="$(grep -E '^langdetect==' requirements.txt)" ||
  { echo "sidecar tests: no langdetect pin in sidecar/align/requirements.txt" >&2; exit 1; }

# The image's Python where there is one, else the machine's.
python=
for p in python3.11 python3; do
  if command -v "$p" >/dev/null; then python="$p"; break; fi
done
[ -n "$python" ] || { echo "sidecar tests: no python3 on PATH, install Python 3.11 or newer" >&2; exit 1; }
"$python" -c 'import sys; sys.exit(sys.version_info < (3, 11))' ||
  { echo "sidecar tests: $("$python" --version) is too old, install Python 3.11 or newer" >&2; exit 1; }

want="$("$python" -c 'import sys; print(sys.executable, sys.version)') $PYTEST $langdetect"

# The stamp is written last: an interrupted install is done again.
if [ ! -f "$venv/stamp" ] || [ "$(cat "$venv/stamp")" != "$want" ]; then
  "$python" -m venv --clear "$venv"
  "$venv/bin/python" -m pip install --quiet --disable-pip-version-check "$PYTEST" "$langdetect"
  printf '%s\n' "$want" >"$venv/stamp"
fi

# No bytecode and no pytest cache: the gate's tree stays clean.
PYTHONDONTWRITEBYTECODE=1 "$venv/bin/python" -m pytest -q -p no:cacheprovider
