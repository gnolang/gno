#!/usr/bin/env bash
# Per-op gas of 256-bit ops: (gas of 200-iteration loop - 100-iteration loop)/100,
# minus the empty loop. usage: u256gas.sh <gno repo root> [lib|builtin]
# lib runs p/gnoswap/uint256/v1 (any tree with it); builtin needs #6387's uint256 type.
set -euo pipefail
D=$(cd "$(dirname "$0")" && pwd); W=$(cd "$1" && pwd); SET=${2:-lib}
P=$W/examples/gno.land/p/demo/u256gasbench
[ -e "$P" ] && { echo "$P exists; not overwriting it" >&2; exit 1; }
T=$(mktemp -d)
trap 'rm -rf "$P" "$T"' EXIT
mkdir -p "$P"; cp "$D/$SET"/z_*_filetest.gno "$P/"
printf 'module = "gno.land/p/demo/u256gasbench"\ngno = "0.9"\n' > "$P/gnomod.toml"
echo 'package u256gasbench' > "$P/doc.gno"
(cd "$W" && go build -o "$T/gno" ./gnovm/cmd/gno)
# Goldens say "Gas: 0" on purpose: each file fails and its FAIL line carries the real gas.
(cd "$W/examples" && "$T/gno" test -v ./gno.land/p/demo/u256gasbench 2>&1 || true) |
	sed -nE 's/^--- FAIL.*z_([a-z]+)_([0-9]+)_filetest.*gas: ([0-9]+)\).*/\1 \2 \3/p' |
	awk '{g[$1" "$2]=$3; op[$1]=1}
	END{e=(g["empty 200"]-g["empty 100"])/100
	  for(o in op) if(o!="empty") printf "%-9s %9.0f\n", o, (g[o" 200"]-g[o" 100"])/100-e}' | sort
