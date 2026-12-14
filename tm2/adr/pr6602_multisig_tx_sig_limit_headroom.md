# PR #6602: Raise the multisig key bounds so governance can set tx_sig_limit up to 16

## Context

Two counts matter below. `TxSigLimit` counts **leaves**, the non-multisig keys at the bottom of a multisig. `MaxTotalKeys` counts **keys**, every node of the multisig: its leaves, every threshold key holding them, and itself.

The gnoland-1 treasury multisigs (core, ecosystem and validator, in gnolang/multisigs) are 4-of-8 over 8 leaves: seven signers plus a salt key that only gives the signer set its own address. None of them can spend. `auth.ValidateSigCount` sums `std.CountSubKeys` over a transaction's signature pubkeys, and `CountSubKeys` counts leaves, not the signatures present, so a 4-of-8 counts 8 against `auth:p:tx_sig_limit`, which is 7 on gnoland-1. The broadcast fails with `TooManySignaturesError` (`signatures: 8, limit: 7`). An aborted ante handler commits nothing, so the failed attempts cost nothing and left the accounts at sequence 0: the signatures already collected stay valid.

Raising the parameter is not possible either. `acd01fa29_multisig_key_structure_bounds.md` made `auth.Params.Validate` refuse a `TxSigLimit` above `(multisig.MaxTotalKeys+1)/2`, and `WillSetParam` runs `Validate` on every write, so a GovDAO proposal setting 8 panics when executed. The cap exists because a multisig with L leaves where each threshold key holds at least two constituents has at most L−1 threshold keys, so up to 2L−1 keys. `2L−1 ≤ MaxTotalKeys` gives `L ≤ (MaxTotalKeys+1)/2`, which is 7 at `MaxTotalKeys = 14`. A higher limit would admit multisigs the verifier rejects with `ErrInvalidPubKey`.

Re-keying the treasuries does not help: a new key set has a new address, and the funds stay at the 8-leaf one.

## Decision

- `multisig.MaxTotalKeys` goes from 14 to 32, so `Params.Validate` admits a `TxSigLimit` up to 16.
- `multisig.MaxNestingDepth` goes from 6 to 7, the deepest a multisig branching at every level reaches within 8 leaves (d levels hold d+1 leaves and 2d+1 keys: 8 leaves, depth 7, 15 keys). Up to a limit of 8, the depth bound refuses no multisig branching at every level that the limit counts, the property `acd01fa29` gave the default limit of 7. Unlike there, `MaxTotalKeys` no longer stops the same shape: it first refuses a branching multisig at 17 leaves.
- `auth.DefaultTxSigLimit` stays 7. This change raises the ceiling only; the live limit stays a governance decision, and on gnoland-1 it moves by a GovDAO proposal setting `auth:p:tx_sig_limit` once nodes run this code.

The two bounds are raised unevenly because they cost differently. Width is cheap: the duplicate scan `MaxTotalKeys` guards stays in the tens of microseconds per `VerifyBytes` call at 32 keys, under a millisecond per rejected transaction. Depth is not: every level is an amino decode of the remaining signature that no gas pays for when the transaction is refused, and keeping the depth bound from refusing any branching multisig a limit of 16 counts would take depth 15, more than doubling that work. So the width gets headroom and the depth gets exactly what a limit of 8 needs. Every ceiling raise is a coordinated halt release while a parameter raise is a vote, so with 32 a multisig of up to 16 leaves, nested within 7 levels, needs only the vote.

Above a limit of 8, depth binds first: a multisig of 9 to 16 leaves is admitted only if it nests within 7 levels. Flat ones do, and so do balanced ones (16 leaves halve in 4 levels); the deepest unbalanced ones, one leaf and one subkey per level for more than 7 levels, are refused although `TxSigLimit` counts their leaves.

## What the wider bounds cost

The bounds guard work done before gas can price it: an ante handler that aborts in `CheckTx` commits nothing, the fee included. Everything that relies on them:

| Relies on | Where | At the new bounds |
|---|---|---|
| Pairwise duplicate scan over the leaves | `PubKeyMultisigThreshold.validate`, which `VerifyBytes` re-runs at every level it reaches | One multisig holds at most 31 leaves (the root counts against the bound), so one scan is at most 465 comparisons (78 before). Re-run per level, the worst multisig, 6 1-of-1 levels over a 1-of-25 key whose constituents hold no keys (they count against `MaxTotalKeys` but not `TxSigLimit`, so the limit does not bound this), totals 2,100 comparisons per `VerifyBytes` call (180 before): about 20 µs (6 µs before). `VerifyBytes` runs up to twice per signature (last row), and at a limit of 16, at most 17 signatures reach it: each signature that verifies counts at least one leaf against the limit, and the ante handler stops at the first that fails. A rejected transaction makes at most 34 such calls, whose duplicate scans take about 0.7 ms in all (about 0.1 ms before, at a limit of 7) |
| One amino decode of the remaining signature per level | `DefaultSigVerificationGasConsumer` walks the levels first, then `VerifyBytes` walks them again, twice for a signature that fails (the second time over the legacy sign payload, `ante.go`) | Linear in depth, three walks per rejected signature. Measured with a 1-of-1 chain carrying a 900 KB signature, about what a 1 MB transaction can hold (Apple M4 Pro, go1.25.9): one `VerifyBytes` call takes 1.2 ms at depth 6 and 1.4 ms at depth 7; the whole ante handler rejecting the transaction takes 3.9 ms at depth 6 and 4.5–4.7 ms at depth 7. One level deeper is refused on the key alone, in about 0.12 ms |
| Recursion bound in the gas consumer | `ValidateStructure` in `DefaultSigVerificationGasConsumer` | same constants |
| Blank-signature walk for simulation | `broadcast.go` `blankSignature` | budget derived from the constants |
| `gnokey add multisig` | checked constructor | derived from the constants |
| Genesis tooling | `gnogenesis verify` and `fork` call `VerifyBytes` | same bounds through `validate` |
| Signature verifications per transaction | `ValidateSigCount` | bounded by the `TxSigLimit` parameter, unchanged at 7 until governance moves it. At 16, up to 32 secp256k1 verifications (~130 µs each, both payloads tried), about 4 ms per rejected transaction |

## Alternatives considered

**Depth 15, aligned with the 16 leaves `MaxTotalKeys` admits.** The two bounds would stop the same shape at every limit up to 16, so no multisig branching at every level that the limit counts would be refused for its depth. Rejected for the cost: measured as above, one `VerifyBytes` call takes 3.1–4.0 ms at depth 15 and a rejected transaction 10–13 ms of `CheckTx`, against 4.5–4.7 ms at depth 7. The shapes it adds are unbalanced multisigs of 9 to 16 leaves nested deeper than 7 levels, which only matter once the limit is above 8; a later release can raise the depth if one is needed.

**The smallest raise**, `MaxTotalKeys` 15 or 16 with `MaxNestingDepth` 7. Rejected: the width costs little to widen, and without headroom every limit above 8 needs a halt release.

**Charge gas per nesting level** rather than keep the depth low. Rejected for the reason `acd01fa29` gives: an ante handler that aborts in `CheckTx` commits nothing, its gas and fee included, so a per-level charge prices only the transactions that succeed, not the refused ones the bound is for.

**Count the signatures present in `ValidateSigCount`** rather than the leaves. A 4-of-8 would count 4 and no vote would be needed. Rejected: it redefines a consensus parameter on every chain, it has to decode the multisignature before `ValidateBasic` and before any gas is charged, and for a nested multisig the count depends on which bits are set rather than on the key.

**Relax only `Params.Validate`.** The treasuries are flat: 8 leaves under one threshold key is 9 keys, within 14, so admitting a limit of 8 without touching the constants would be enough for them. Rejected: it reopens the gap `acd01fa29` closed, a nested 8-leaf multisig of 15 keys that the limit permits and the verifier refuses.

**Raise `MaxTotalKeys` and keep `MaxNestingDepth` at 6.** The same gap along depth at a limit of 8: an 8-leaf multisig branching at every level reaches depth 7 and would be refused.

## Consequences

**Consensus-breaking, coordinated release only.** The accepted set of multisigs grows: those holding 15 to 32 keys, or nested exactly 7 levels deep, pass `ValidateStructure` on new nodes and fail with `ErrInvalidPubKey` on old ones. Some of them pass `ValidateSigCount` at the default limit, for example 7 leaves each behind a 1-of-1 wrapper: 15 keys, counting 7. A `tx_sig_limit` write of 8 to 16 succeeds on new nodes and panics on old ones. A mixed network forks on either, so this ships in a halt release and never in a rolling one.

No multisig accepted today is rejected: both bounds and the parameter cap only loosen.

**A limit above 8 leaves a depth gap.** Once governance sets `tx_sig_limit` past 8, a multisig branching at every level whose leaves fit the limit can still be refused with `ErrInvalidPubKey` for nesting deeper than 7 levels. Closing that gap for a limit L takes a release raising `MaxNestingDepth` to L−1.

Two kinds of past transaction would change result on this binary: a signature whose multisig fell between the old and new bounds (15 to 32 keys, or exactly 7 levels; past 32 keys or 7 levels it still fails), and a `tx_sig_limit` write of 8 to 16, which panicked under the old cap. A node replaying gnoland-1 blocks with this binary would compute a different result for either. v1.8.0 cannot replay the history before its halt at height 1,651,500, and this change builds on it, so only the blocks since can be replayed with it. gnoreplay replayed heights 1,651,501 to 2,183,274 with this change and reproduced every recorded app hash, so those blocks hold neither. Blocks after 2,183,274 are not covered here; gnoreplay replays the release candidate before the halt.

## Tests

- `tm2/pkg/sdk/auth`:
  - `TestAnteHandlerMultisigFourOfEight`: a 4-of-8 transaction is refused at the default limit with no fee or sequence change, then accepted unchanged at 8.
  - `TestAnteHandlerMultisigAtHighestTxSigLimit`: at a limit of `(MaxTotalKeys+1)/2`, the flat multisig over that many leaves and the deepest one `MaxNestingDepth` admits over them pass the ante handler, simulate included; one level deeper is refused with `ErrInvalidPubKey`.
  - `TestWillSetParam`: accepts `(MaxTotalKeys+1)/2` and refuses one more.
- `tm2/pkg/crypto/multisig`: `TestTotalKeys` pins `MaxTotalKeys` at twice a literal `maxTxSigLimit = 16` and checks that the 31-key multisig halving 16 leaves at every level validates; `TestBranchingKeyDepth` pins `MaxNestingDepth` at 7, checks that the deepest multisig branching at every level validates at each depth from 2 to 7 (8 leaves at depth 7), and that the 9-leaf one a level deeper is refused. Moving either constant fails one of them.
- `gno.land/pkg/integration/testdata/gnokey_multisig_tx_sig_limit.txtar`: the full flow with gnokey `sign`, `multisign` and `broadcast`, raising the limit with a GovDAO proposal built by `NewSysParamInt64PropRequest`, the call a gnoland-1 proposal would make.
