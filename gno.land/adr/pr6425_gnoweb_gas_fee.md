# ADR: gnoweb prices its gnokey commands at the chain's gas price

## Context

The gnokey commands gnoweb offers for copy-paste (the Actions page and the
`<gno-form exec>` command block) hardcoded `-gas-fee 1000000ugnot
-gas-wanted 1_000_000_000` (#6276): every copied call paid 1 GNOT, whatever
gas it used. The gas price is not a constant: tm2 moves it every block and
the node answers it on `auth/gasprice` (`1ugnot/1000gas` on mainnet and onyx
today). gnokey's default fast mode simulates before broadcasting and stops a
call that would run out of gas, charging nothing (#1702, #4951). A wugnot
Deposit uses 7 to 9 M gas on onyx; a small addpkg ~2.6 M on a local chain.
An optional indexer (#6231) knows what recent calls used.

## Decision

- **Gas.** Both commands ask for 10,000,000 gas by default: several times what
  common calls use, though not governance ones (a GovDAO vote used 16.6 to
  18.8 M on mainnet, `gnops/valopers.Register` 40 to 83 M on onyx). With an
  indexer and at least 3 of the function's last 20 successful calls, the
  commands ask for twice a call's gas, rounded up to 100 k, at least 1 M and
  at most what 1 GNOT pays for at the price, up to 1,000 M (the old hardcoded
  gas). The fast-mode command is lowered below 10 M from the most any call
  used: a measure too low costs nothing there, so it covers every recent call.
  Both modes are raised above 10 M from the median call's: the secure-mode
  commands (`-broadcast=false`, sign, then `gnokey broadcast -dry-run … &&
  gnokey broadcast …`) are never lowered, as a measure too low there means
  signing again, and a raise costs real fees, so it follows the typical call
  and one costly call among cheap ones raises no one's fee. No indexer or no
  read yet keep 10 M. A failed read keeps the last measure, and a partial one
  (the indexer stopped short of older blocks) keeps it for each function it
  saw fewer calls of, both for up to 15 minutes. Only a realm path is read: a
  form on a `/u/` page names a path no call targets.
- **Fee.** `ceil(gas × price.Amount × 3 / price.Gas)` in the price's denom:
  30,000 ugnot (0.03 GNOT) for 10 M today. tm2 moves the price by at least
  one unit per busy block, so at 1 ugnot per 1,000 gas the first busy block
  doubles it; ×3 covers two in a row. Once the amount is large, a full block
  raises it about 4.3% (compressor 10, target 70%), and ×3 covers about 26
  full blocks. A fee that is too low is rejected at CheckTx, for free.
- **Price.** Decided once, at 10 M. A ugnot fee is capped at 1 GNOT (the
  old hardcoded fee): the ×3 shrinks, but the fee still pays the gas at the
  price read, up to 100 ugnot per 1,000 gas, and the note says it is capped
  instead of ×3. Above that, or for a zero, invalid or overflowing price,
  the price falls back to 1 ugnot per 1,000 gas. For a ugnot price read but
  too high, the note gives that fallback and the fee's ×3 or cap, then the
  chain's price and says to raise `-gas-fee`, since the node would reject
  the fee; otherwise it says "an estimated … (the chain's price was
  unavailable)". The same price is applied to the
  measured gas, so a page shows one price.
- **Indexer data.** Only a successful single-`MsgCall` transaction into the
  package counts, with a Go identifier of at most 64 bytes for a function
  and a positive gas use. gnoweb re-checks every row: on onyx, the
  indexer's wugnot filter also returns `auth/create_session` rows (~1.36 M,
  typed `UnexpectedMessage`) that would pass for cheap Deposits.
- **No page waits.** The price is fetched lazily (a `sync.OnceValue` in the
  render context, called only by a `<gno-form exec>`; the Actions page asks
  only when it lists a crossing function, the only kind with a command) and
  cached stale-while-revalidate for 30 s; a read waits only while no price is
  usable, at most 2 s, on one shared query each caller can leave. A failed
  query keeps the last good price for up to 90 s; past that the note says
  the fee is estimated rather than label an old price the chain's. Indexer
  reads never block a page:
  the first view shows 10 M while one background read of the package's last
  100 transactions fills a cache kept 5 minutes (30 s after a failure), with
  at most 4 reads in flight and 1,024 packages. A full cache drops the least
  recently viewed package, which shows 10 M again until its next read; at
  today's sizes (about 450 realms on mainnet, 850 on onyx) none is dropped.
- **Note.** Each mode has its own two-line note under the command, which
  follows the mode switch and is never copied: the fee, the gas (and where
  a measured gas comes from: the most recent calls used for a lowered gas,
  what half of them used for a raised one), the price, the ×3 or the 1 GNOT
  cap, no
  refund, how the mode simulates, and, unless the fee is capped or the
  price too high, the `-gas-fee` to add per 1,000 gas when the call needs
  more than it asks for. Gas there reads in millions rounded up to 0.1 M,
  so the cap matches `-gas-wanted` and "at most" holds.

## Trust model

Indexer data is not consensus data. Lowering the gas from it only touches
the fast-mode command, which gnokey simulates before charging anything: a
wrong indexer, or a few cheap calls made to drag the measure down, cannot
make a secure-mode transaction fail and still pay. Raising it touches both
modes, but costs at most what the old hardcoded gas and fee charged on
every call (1,000 M gas for 1 GNOT): a measure inflated on purpose cannot
make a command cost more than master did. A raise follows the median of the
last 20 calls, so inflating a function's fee means outnumbering its real
calls with costly ones, each paid for, and lasts at most 15 minutes once
they leave the indexer's window.

## Alternatives considered

- **Simulate each call server-side** for an exact gas: one node simulation
  per function per page view, with arguments the user has not typed yet,
  and a realm could make its own page expensive to render. gnokey already
  simulates at broadcast, with the real arguments.
- **A fixed lower fee** (e.g. `10000ugnot`): cheaper today, but a busy chain
  raises the price and the command fails with no hint why.
- **Lower the secure-mode gas too**: a wrong measure would send the reader
  back to signing, which this mode may do offline. **Wait for the first
  indexer read**: a slow indexer would slow pages. **Poll the indexer**:
  load for packages nobody views.

## Consequences

- A copied call costs 0.03 GNOT at today's price instead of 1 GNOT, less in
  fast mode when the function's recent calls are cheaper, and more, up to
  1 GNOT, in both modes when their median call needs more than 5 M gas. A
  heavy function with fewer than 3 recent calls stays at 10 M and fails the
  simulation or the dry run for free. A gas raised from the indexer says so
  in both notes. A price in another
  denom than ugnot is never raised, as no 1 GNOT cap bounds it.
- At most one `auth/gasprice` query per 30 s and one indexer read per
  package per 5 minutes while it is among the 1,024 most recently viewed;
  none for pages without a command.
- The fallback is in ugnot: on a chain with another fee denom the fallback
  tx is rejected at CheckTx, which charges nothing. `auth/gasprice` does not
  expose the node's own `min_gas_prices`; a node with a higher floor also
  rejects at CheckTx.
- `gnokey broadcast` does not simulate, so the secure-mode commands run
  `gnokey broadcast -dry-run` (a flag every gnokey has) on the signed tx
  first, chained with `&&`: a failed dry run exits non-zero, so pasting the
  block never broadcasts it. Without an indexer, on a package's first view,
  or for a call that needs more than its measure, a call that would run out
  of gas (a GovDAO vote at 10 M) stops there, for free, and the reader
  raises `-gas-wanted` and signs again; the fast-mode command fails at
  simulation, for free. The fast mode's simulation runs at the block's gas
  limit and prints what the call used; the dry run runs at the tx's own
  limit, so its GAS USED is only that limit. Both notes give the `-gas-fee`
  to add per 1,000 gas.
  The dry run skips the price check (`ante.go`, `!simulate`): a fee the
  price has outgrown since it was read (a rise past ×3, or past what a
  capped fee covers) passes it and is rejected at CheckTx, also for free.
- The `$run` page is untouched: it keeps its own editable defaults
  (`components.RunGas`, 50 M gas for 0.1 GNOT) and has no dry run.
- gnoweb-only change. Automatic gas in gnokey would be the exact answer
  (#3703, a meta issue closed as not planned); gnoweb can print it if a
  gnokey release offers it.
