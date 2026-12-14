# ADR: native 256-bit kernels for the uint256 library (`math/u256`)

## Context

`p/gnoswap/uint256/v1` (from #6608) does 256-bit math in Gno on `[4]uint64`.
Its multiply and divide paths are interpreted loop by loop, so one `MulDiv` costs
~545k gas and a 1-step gnoswap swap spends ~76% of its gas in the library.
#6387 proposes built-in `int256`/`uint256` types instead; that is a language
change, while every other Gno value stays `int64`-sized.

## Decision

Add a stdlib package `math/u256` with four natives on `[4]uint64`
(least-significant limb first) and route the library's expensive operations
through them. Add, Sub, compare and shifts stay in Gno: the native call costs
more than the four-limb loop.

| native | returns | zero divisor |
|---|---|---|
| `Mul(x, y)` | low 256 bits, overflow | — |
| `DivMod(x, y)` | q, r | zeros |
| `MulMod(x, y, m)` | `x*y mod m` over 512 bits | zero |
| `MulDiv(x, y, d)` | `floor(x*y/d)`, inexact, overflow | overflow=true |

Natives never panic (stdlib convention); the library keeps its own zero checks
and panic messages, so its API and behaviour are unchanged, except when
`z.DivMod(x, y, m)` gets aliased pointers. Both inputs are now copied before
anything is written:
- `z == m` always leaves the remainder there; the Gno version left the quotient
  on its long-division path.
- `z == x` with `x < y` sets `m = x`; the Gno version cleared `z` (and so `x`)
  first and set `m = 0`.

A nil operand now always panics (nil-pointer error): every operand is read for
the native call. The Gno `MulMod` returned 0 for a zero `x` with a nil `y`, and
`MulDiv` reported a zero denominator before reading a nil `a` or `b`; keeping
those early checks costs 33-65% more gas per call.

Gas rows are flat (fixed-size operands), priced at the slowest benchmarked shape.

## Measurements

Per-op gas, filetest loop 200 vs 100 minus the empty loop, same tree, before/after
(reproduce: `gnovm/cmd/calibrate/u256gas/u256gas.sh <repo root>`):

| op | Gno library | native | ratio |
|---|---:|---:|---:|
| Mul | 112,779 | 8,886 | 13× |
| MulOverflow | 120,304 | 9,232 | 13× |
| Div / Mod | ~417,000 | 15,047 | 28× |
| MulMod | 559,644 | 15,976 | 35× |
| MulDiv | 545,438 | 13,245 | 41× |
| MulDivRoundingUp | 1,146,841 | 15,842 | 72× |
| Add / Sub / Lt (unchanged) | ~24,000 | ~24,000 | 1× |

Native Go time on an Apple M5, slowest shape: Mul ~215 ns, DivMod/MulMod/MulDiv 455–475 ns.
Of each native op's ~9–16k gas, at most 1.6k is the native work; the rest is the
Gno call, the array conversions and the result allocation.

Whole swaps: gnoswap's 57 router scenarios (248 pool swaps), gas per swap,
same scenarios and call counts on both sides (gnoswap `bd08145`, `gno test -v
./gno.land/r/gnoswap/scenario/router` with a frame probe counting gas per `Swap`;
reproduce: `gnovm/cmd/calibrate/u256gas/swap/swap.sh`):

| steps per swap | swaps | before | after | ratio | library share after | gas per library call after |
|---|---:|---:|---:|---:|---:|---:|
| 1 | 172 | 16.8M | 9.7M | 1.7× | 59% | 19k |
| 2 | 52 | 19.1M | 11.3M | 1.7× | 56% | 17k |
| 3–10 | 5 | 34.8M | 15.9M | 2.2× | 64% | 17k |
| 11–50 | 2 | 188M | 62.6M | 3.0× | 74% | 14k |
| 300+ | 17 | 7.78B | 3.43B | 2.3× | 74% | 10k |

What remains is ~300 cheap library calls per swap (Add, Sub, Rsh, Zero, Clone),
each ~10–24k gas of Gno call and allocation cost. A native would not lower that:
a native call already costs ~9k on its own.

## Why the result holds

- Same machine, same tree, same filetest loops for both columns; only the two
  library files differ. Loop counts and operands are identical.
- The gas rows are estimates: an M5 run ×3.4, the high end of the Xeon-to-M5
  ratio on math/big op benches (2.86–3.37; cheap ops give 1.6–2.0, so the ratio
  depends on the kind of work). Record:
  `gnovm/cmd/calibrate/u256_native_bench_m5_arm64.txt`. They need recalibrating
  on the reference Xeon 8168. Even at 5× the row value the native ops stay
  >9× cheaper: native work is ≤12% of each op's gas.
- `u256_test.go` checks 20k random inputs against `math/big`; the library's
  existing tests pass unchanged.

## Alternatives considered

1. **Built-in `uint256` (#6387).** About 1.2k gas per MulDiv, operators, no
   object storage; a 1-step swap was estimated at ~4.3M, ~2.3× below this
   change's 9.7M. Costs a language change, VM ops, gas constants and a new value
   kind. Natives remove the heavy ops' cost (13–73×) without any of that; the
   remaining gap is per-call overhead, which only a built-in type or cheaper
   Gno calls remove. Revisit if that 2.3× matters in practice or 256-bit math
   spreads past AMMs and bridges.
2. **Two primitives** (512-bit product, 512/256 divmod) composed in Gno. Fewer
   gas rows, but one more native crossing per MulDiv/MulMod, which dominates.
3. **Limb-level Knuth division in Go** instead of `math/big`. Likely 2–3× less
   native time; not worth it while native work is ≤12% of op gas.

## Consequences

- New stdlib import path `math/u256`; four gas-table rows, re-measured with the
  rest of the table when it is regenerated on the reference Xeon.
- Ships only through a new genesis or a chain upgrade, like every stdlib before
  it: stdlibs enter state at genesis, and `VMKeeper.Initialize` panics on one
  that is missing, so this binary will not start on state without `math/u256`.
- The library's Gno `udivrem` stays (string conversion uses it) and so does
  `umul` (it rebuilds the MulDiv overflow message); `umulHop`, `umulStep` and the
  Barrett `reduce4`/`Reciprocal` path are now unused by the library's own ops but
  kept to stay diff-aligned with upstream gnoswap.
