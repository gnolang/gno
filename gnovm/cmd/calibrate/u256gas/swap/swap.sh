#!/bin/bash
# Gas per gnoswap pool Swap, grouped by swap steps (ADR whole-swap table).
# usage: swap.sh <gno tree with gnoswap contracts> <dir with arithmetic.gno+fullmath.gno>
# The gno tree gets probe.patch applied; the library files are copied over its own.
set -euo pipefail
D=$(cd "$(dirname "$0")" && pwd); G=$(cd "$1" && pwd); SRC=$2
git -C "$G" apply --check "$D/probe.patch" 2>/dev/null && git -C "$G" apply "$D/probe.patch"
(cd "$G" && go build -o "$G/gno-probe" ./gnovm/cmd/gno)
L=$G/examples/gno.land/p/gnoswap/uint256/v1
for f in arithmetic.gno fullmath.gno; do rm -f "$L/$f"; cp "$SRC/$f" "$L/$f"; done # rm: setup.py may leave symlinks
OUT=$(mktemp)
(cd "$G/examples" && "$G/gno-probe" test -v ./gno.land/r/gnoswap/scenario/router 2>&1 | grep '^PROBE' > "$OUT") || true
echo "$(wc -l < "$OUT") swaps probed"
python3 "$D/group.py" "$OUT"
