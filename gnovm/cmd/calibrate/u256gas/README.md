# u256gas — per-op gas of 256-bit math

Reproduces the per-op table in `gnovm/adr/prxxxx_u256_natives.md`:

    ./u256gas.sh <gno repo root>          # library ops (p/gnoswap/uint256/v1)
    ./u256gas.sh <#6387 checkout> builtin # built-in uint256 operators, for comparison

Run it once on a tree without the natives to get the "Gno library" column.
`lib/` and `builtin/` hold the same ops on the same operands, in loops of 100
and 200. Their `Gas: 0` goldens fail by design, so they live outside `examples/`.
