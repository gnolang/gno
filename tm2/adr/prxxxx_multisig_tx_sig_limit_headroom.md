# PR #xxxx: Raise the multisig key bounds so governance can set tx_sig_limit up to 16

## Context

The gnoland-1 treasury multisigs (core, ecosystem and validator, in gnolang/multisigs) are 4-of-8 keys: seven signers plus a salt key that only gives the signer set its own address. None of them can spend. `auth.ValidateSigCount` sums `std.CountSubKeys` over a transaction's signature pubkeys, and `CountSubKeys` counts every leaf key of a multisig, not the signatures present, so a 4-of-8 counts 8 against `auth:p:tx_sig_limit`, which is 7 on gnoland-1. The broadcast fails with `TooManySignaturesError` (`signatures: 8, limit: 7`). An aborted ante handler commits nothing, so the failed attempts cost nothing and left the accounts at sequence 0: the signatures already collected stay valid.

Raising the parameter is not possible either. `acd01fa29_multisig_key_structure_bounds.md` made `auth.Params.Validate` refuse a `TxSigLimit` above `(multisig.MaxTotalKeys+1)/2`, and `WillSetParam` runs `Validate` on every write, so a GovDAO proposal setting 8 panics when executed. The cap exists because `TxSigLimit` counts leaves while `MaxTotalKeys` counts every node: a key with L leaves where each threshold key holds at least two constituents has at most L−1 threshold keys, so up to 2L−1 nodes. `2L−1 ≤ MaxTotalKeys` gives `L ≤ (MaxTotalKeys+1)/2`, which is 7 at `MaxTotalKeys = 14`. A higher limit would admit keys the verifier rejects with `ErrInvalidPubKey`.

Re-keying the treasuries does not help: a new key set has a new address, and the funds stay at the 8-key one.

## Decision

- `multisig.MaxTotalKeys` goes from 14 to 32, so `Params.Validate` admits a `TxSigLimit` up to 16.
- `multisig.MaxNestingDepth` goes from 6 to 15, the deepest a key branching at every level reaches within 16 leaves (d levels spend d+1 leaves and 2d+1 keys: 16 leaves, depth 15, 31 keys). The depth and size bounds therefore keep stopping the same shape, the invariant `acd01fa29` set up and `TestBranchingKeyDepth` checks.
- `auth.DefaultTxSigLimit` stays 7. This change raises the ceiling only; the live limit stays a governance decision, and on gnoland-1 it moves by a GovDAO proposal setting `auth:p:tx_sig_limit` once nodes run this code.

32 rather than the exact fit for 8 (`MaxTotalKeys = 16`, `MaxNestingDepth = 7`): every ceiling raise is a coordinated halt release, while a parameter raise is a vote. With 32, a multisig of up to 16 keys needs only the vote.

## What the wider bounds cost

The bounds guard work done before gas can price it: an ante handler that aborts in `CheckTx` commits nothing, the fee included. Everything that relies on them:

| Relies on | Where | At the new bounds |
|---|---|---|
| Pairwise duplicate scan over the leaves | `PubKeyMultisigThreshold.validate`, run by `VerifyBytes` at every level | at most 31 leaves (the root counts against the bound), 465 comparisons (78 before) |
| One amino decode of the remaining signature per level | `VerifyBytes`; `consumeMultisignatureVerificationGas` walks it again | linear in depth. Measured on a 1-of-1 chain carrying a 900 KB signature (Apple M4 Pro, go1.25.9): 1.3 ms per `VerifyBytes` at depth 6, 3.1 ms at depth 15. The signature is bounded by the transaction size |
| Recursion bound in the gas consumer | `ValidateStructure` in `DefaultSigVerificationGasConsumer` (`ante.go`) | same constants |
| Blank-signature walk for simulation | `broadcast.go` `blankSignature` | budget derived from the constants |
| `gnokey add --multisig` | checked constructor | derived from the constants |
| Genesis tooling | `gnogenesis verify` and `fork` call `VerifyBytes` | same bounds through `validate` |
| Signature verifications per transaction | `ValidateSigCount` | bounded by the `TxSigLimit` parameter, unchanged at 7 until governance moves it. At 16, about 2 ms of secp256k1 verification (~130 µs each) per rejected transaction |

## Consequences

**Consensus-breaking, coordinated release only.** The accepted set of multisig keys grows: keys of 15 to 32 keys in total, or nested 7 to 15 levels deep, pass `ValidateStructure` on new nodes and fail with `ErrInvalidPubKey` on old ones. Some of them pass `ValidateSigCount` at the default limit, for example 7 leaves each behind a 1-of-1 wrapper: 15 keys, counting 7. A `tx_sig_limit` write of 8 to 16 succeeds on new nodes and panics on old ones. A mixed network forks on either, so this ships in a halt release and never in a rolling one.

No key accepted today is rejected: both bounds and the parameter cap only loosen.

A transaction in a past block whose key exceeded the old bounds failed on the binary that ran it and would pass on this one. A node syncing gnoland-1 history with one binary would compute a different result for it. History was not scanned for such a key here; a replay of gnoland-1 history with this binary would surface one as an app-hash mismatch.

## Alternatives considered

**Exact fit for 8**, `MaxTotalKeys = 16` and `MaxNestingDepth = 7`. The smallest change, rejected for the headroom argument above: the next multisig wider than 8 keys would need another halt release.

**Count the signatures present in `ValidateSigCount`** rather than the keys. A 4-of-8 would count 4 and no vote would be needed. Rejected: it redefines a consensus parameter on every chain, it has to decode the multisignature before `ValidateBasic` and before any gas is charged, and for a nested key the count depends on which bits are set rather than on the key.

**Relax only `Params.Validate`.** The treasuries are flat: 8 leaves under one threshold key is 9 keys, within 14, so admitting a limit of 8 without touching the constants would be enough for them. Rejected: it reopens the gap `acd01fa29` closed, a nested 8-leaf key of 15 keys that the limit permits and the verifier refuses.

**Raise `MaxTotalKeys` and keep `MaxNestingDepth` at 6.** The same gap along depth: a 16-leaf key branching at every level reaches depth 15 within 32 keys and would be refused.

## Tests

- `tm2/pkg/sdk/auth`: `TestAnteHandlerMultisigFourOfEight`, a 4-of-8 transaction refused at the default limit with no fee or sequence change, then accepted unchanged at 8; `TestWillSetParam` accepts 16 and refuses 17.
- `tm2/pkg/crypto/multisig`: `TestTotalKeys` and `TestBranchingKeyDepth` build their keys from a literal `maxTxSigLimit = 16`, so moving either constant fails them first.
- `gno.land/pkg/integration/testdata/gnokey_multisig_tx_sig_limit.txtar`: the full flow with gnokey, `sign`, `multisign` and `broadcast`, raising the limit through `gno.land/r/sys/params`.
