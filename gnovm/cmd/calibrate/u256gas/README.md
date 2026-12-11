# u256gas — per-op gas of 256-bit math

Reproduces the per-op table in `gnovm/adr/pr6609_u256_natives.md`:

    ./u256gas.sh <gno repo root>          # library ops (p/gnoswap/uint256/v1)
    ./u256gas.sh <#6387 checkout> builtin # built-in uint256 operators, for comparison

Run it once on a tree without the natives to get the "Gno library" column.
`lib/` and `builtin/` hold the same ops on the same operands, in loops of 100
and 200. Their `Gas: 0` goldens fail by design, so they live outside `examples/`.

## Whole swaps

`swap/` reproduces the ADR's whole-swap table: gas per gnoswap pool `Swap`,
grouped by swap steps, with the library's share of it.

1. Make a throwaway gno worktree and link gnoswap's contracts into it, from a
   gnoswap checkout at `bd08145`: `GNO_REPO_NAME=<worktree dir name> python3 setup.py -w <its parent>`.
2. `swap/swap.sh <worktree> <dir with arithmetic.gno and fullmath.gno>`, once
   with gnoswap's own library files (before) and once with this tree's (after).

`swap.sh` applies `probe.patch` (a frame hook that logs gas per `Swap` and per
library call; never merge it), builds `gno`, runs
`gno.land/r/gnoswap/scenario/router`, and prints `group.py`'s table.
