# PR #xxxx: Raise the multisig key bounds so governance can set tx_sig_limit up to 16

## Context

Two counts matter below. `TxSigLimit` counts **leaves**, the non-multisig keys at the bottom of a multisig. `MaxTotalKeys` counts **keys**, every node of the multisig: its leaves, every threshold key holding them, and itself.

The gnoland-1 treasury multisigs (core, ecosystem and validator, in gnolang/multisigs) are 4-of-8 over 8 leaves: seven signers plus a salt key that only gives the signer set its own address. None of them can spend. `auth.ValidateSigCount` sums `std.CountSubKeys` over a transaction's signature pubkeys, and `CountSubKeys` counts leaves, not the signatures present, so a 4-of-8 counts 8 against `auth:p:tx_sig_limit`, which is 7 on gnoland-1. The broadcast fails with `TooManySignaturesError` (`signatures: 8, limit: 7`). An aborted ante handler commits nothing, so the failed attempts cost nothing and left the accounts at sequence 0: the signatures already collected stay valid.

Raising the parameter is not possible either. `acd01fa29_multisig_key_structure_bounds.md` made `auth.Params.Validate` refuse a `TxSigLimit` above `(multisig.MaxTotalKeys+1)/2`, and `WillSetParam` runs `Validate` on every write, so a GovDAO proposal setting 8 panics when executed. The cap exists because a multisig with L leaves where each threshold key holds at least two constituents has at most L−1 threshold keys, so up to 2L−1 keys. `2L−1 ≤ MaxTotalKeys` gives `L ≤ (MaxTotalKeys+1)/2`, which is 7 at `MaxTotalKeys = 14`. A higher limit would admit multisigs the verifier rejects with `ErrInvalidPubKey`.

Re-keying the treasuries does not help: a new key set has a new address, and the funds stay at the 8-leaf one.

## Decision

- `multisig.MaxTotalKeys` goes from 14 to 32, so `Params.Validate` admits a `TxSigLimit` up to 16.
- `multisig.MaxNestingDepth` goes from 6 to 15, the deepest a multisig branching at every level reaches within 16 leaves (d levels hold d+1 leaves and 2d+1 keys: 16 leaves, depth 15, 31 keys). The depth and size bounds therefore keep stopping the same shape, the invariant `acd01fa29` set up and `TestBranchingKeyDepth` checks.
- `auth.DefaultTxSigLimit` stays 7. This change raises the ceiling only; the live limit stays a governance decision, and on gnoland-1 it moves by a GovDAO proposal setting `auth:p:tx_sig_limit` once nodes run this code.

The smallest raise that admits 8 is `MaxTotalKeys` 15 (or 16, to keep it twice the highest limit) with `MaxNestingDepth` 7. 32 leaves headroom instead: every ceiling raise is a coordinated halt release, while a parameter raise is a vote, so with 32 a multisig of up to 16 leaves needs only the vote.

## What the wider bounds cost

The bounds guard work done before gas can price it: an ante handler that aborts in `CheckTx` commits nothing, the fee included. Everything that relies on them:

| Relies on | Where | At the new bounds |
|---|---|---|
| Pairwise duplicate scan over the leaves | `PubKeyMultisigThreshold.validate`, which `VerifyBytes` re-runs at every level it reaches | One multisig holds at most 31 leaves (the root counts against the bound), so one scan is at most 465 comparisons (78 before). Re-run per level, the worst multisig, a chain of 1-of-1 levels over constituents that hold no keys (they count against `MaxTotalKeys` but not `TxSigLimit`, so the limit does not bound this), totals 2,310 comparisons per `VerifyBytes` call (180 before): about 29 µs (6 µs before) |
| One amino decode of the remaining signature per level | `DefaultSigVerificationGasConsumer` walks the levels first, then `VerifyBytes` walks them again, twice for a signature that fails (the second time over the legacy sign payload, `ante.go`) | Linear in depth, three walks per rejected signature. Measured with a 1-of-1 chain carrying a 900 KB signature, about what a 1 MB transaction can hold (Apple M4 Pro, go1.25.9): one `VerifyBytes` call takes 1.3–1.5 ms at depth 6 and 3.1–4.0 ms at depth 15; the whole ante handler rejecting the transaction takes 4–5 ms at depth 6 and 10–13 ms at depth 15 |
| Recursion bound in the gas consumer | `ValidateStructure` in `DefaultSigVerificationGasConsumer` | same constants |
| Blank-signature walk for simulation | `broadcast.go` `blankSignature` | budget derived from the constants |
| `gnokey add multisig` | checked constructor | derived from the constants |
| Genesis tooling | `gnogenesis verify` and `fork` call `VerifyBytes` | same bounds through `validate` |
| Signature verifications per transaction | `ValidateSigCount` | bounded by the `TxSigLimit` parameter, unchanged at 7 until governance moves it. At 16, up to 32 secp256k1 verifications (~130 µs each, both payloads tried), about 4 ms per rejected transaction |

## Alternatives considered

**The smallest raise**, `MaxTotalKeys` 15 or 16 with `MaxNestingDepth` 7. Rejected for the headroom argument in the Decision.

**Count the signatures present in `ValidateSigCount`** rather than the leaves. A 4-of-8 would count 4 and no vote would be needed. Rejected: it redefines a consensus parameter on every chain, it has to decode the multisignature before `ValidateBasic` and before any gas is charged, and for a nested multisig the count depends on which bits are set rather than on the key.

**Relax only `Params.Validate`.** The treasuries are flat: 8 leaves under one threshold key is 9 keys, within 14, so admitting a limit of 8 without touching the constants would be enough for them. Rejected: it reopens the gap `acd01fa29` closed, a nested 8-leaf multisig of 15 keys that the limit permits and the verifier refuses.

**Raise `MaxTotalKeys` and keep `MaxNestingDepth` at 6.** The same gap along depth: a 16-leaf multisig branching at every level reaches depth 15 within 32 keys and would be refused.

## Consequences

**Consensus-breaking, coordinated release only.** The accepted set of multisigs grows: those holding 15 to 32 keys, or nested 7 to 15 levels deep, pass `ValidateStructure` on new nodes and fail with `ErrInvalidPubKey` on old ones. Some of them pass `ValidateSigCount` at the default limit, for example 7 leaves each behind a 1-of-1 wrapper: 15 keys, counting 7. A `tx_sig_limit` write of 8 to 16 succeeds on new nodes and panics on old ones. A mixed network forks on either, so this ships in a halt release and never in a rolling one.

No multisig accepted today is rejected: both bounds and the parameter cap only loosen.

Two kinds of past transaction would change result on this binary: a signature whose multisig fell between the old and new bounds (15 to 32 keys, or 7 to 15 levels; past 32 keys or 15 levels it still fails), and a `tx_sig_limit` write of 8 to 16, which panicked under the old cap. A node syncing gnoland-1 history with one binary would compute a different result for either. History was not scanned for them here; a replay of gnoland-1 history with this binary would surface one as an app-hash mismatch.

## Tests

- `tm2/pkg/sdk/auth`:
  - `TestAnteHandlerMultisigFourOfEight`: a 4-of-8 transaction is refused at the default limit with no fee or sequence change, then accepted unchanged at 8.
  - `TestAnteHandlerMultisigAtHighestTxSigLimit`: at a limit of `(MaxTotalKeys+1)/2`, the flat multisig over that many leaves and the deepest one branching at every level pass the ante handler, simulate included.
  - `TestWillSetParam`: accepts `(MaxTotalKeys+1)/2` and refuses one more.
- `tm2/pkg/crypto/multisig`: `TestTotalKeys` pins `MaxTotalKeys` at twice a literal `maxTxSigLimit = 16`, and `TestBranchingKeyDepth` pins `MaxNestingDepth` at `maxTxSigLimit − 1`, so moving either constant fails one of them.
- `gno.land/pkg/integration/testdata/gnokey_multisig_tx_sig_limit.txtar`: the full flow with gnokey `sign`, `multisign` and `broadcast`, raising the limit with a GovDAO proposal built by `NewSysParamInt64PropRequest`, the call a gnoland-1 proposal would make.
