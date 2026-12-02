# PR #6537: Gas cost of an ML-DSA-65 signature

## Context

The ante handler charges two things per signature: the transaction's bytes at
`TxSizeCostPerByte` (default 10) for everything it carries, and a flat
verification cost per key type from `auth.Params`, `SigVerifyCostED25519`
(590) and `SigVerifyCostSecp256k1` (1000). An ML-DSA-65 key needs its own
flat cost, and the param it lives in must not break chains whose params were
stored before it existed.

## Decision

Add `SigVerifyCostMLDSA65`, default 1400, settable by governance through the
`auth` module's `p:sig_verify_cost_mldsa65` key and validated positive like
the others.

### The value

It scales the ed25519 cost by measured `VerifyBytes` time, from
`go test -run XXX -bench VerifyBytes ./tm2/pkg/crypto/mldsa65/`, which
verifies one 128-byte message per key type:

| machine | ed25519 | secp256k1 | ML-DSA-65 | 590 x ML-DSA / ed25519 |
|---|---|---|---|---|
| Intel i5-12600H, previous round | 33 us | 113 us | 76 us | 1360 |
| Intel Xeon Silver 4114, this round | 87 us | 625 us | 207 us | 1404 |

1400 rounds those up. Scaling from secp256k1 instead would give 330 to 670;
the higher figure keeps the new key no cheaper per microsecond of
verification than ed25519, the cheapest existing key.

The existing costs are on their own historic scale, far below the store's
nanosecond-calibrated `DefaultGasConfig` (59 000 per random read). This PR
does not recalibrate them; it only places ML-DSA-65 consistently beside them.

### What the size already charges

Since `ante.go` requires the public key in every signature after height 0,
every ML-DSA-65 signature carries 3309 bytes of signature and 1952 bytes of
key. Measured through the ante handler in the auth test environment, one
signer, one test message:

| key | tx bytes | ante gas |
|---|---|---|
| ed25519 | 210 | 2 690 |
| secp256k1 | 213 | 3 130 |
| ML-DSA-65 | 5 380 | 55 200 |

The size term is 97% of the ML-DSA-65 figure, so the cost of carrying and
storing the bytes, which dominates, scales with the existing size param, and
the flat 1400 only has to cover the CPU. The figure leaves out store gas: the
key is also kept in the account, about 2 KB more per read and write of it,
priced by the store's per-byte costs wherever the account is accessed under
a gas meter. This PR changes no metering rule.

### Params stored before the field

The params keeper stores one key per field, named by its JSON name
(`params.SetStruct`, `p:sig_verify_cost_mldsa65`), so the field's position
does not matter to the store, and an older binary reading the store ignores
the extra key. Position matters only to amino's binary encoding of `Params`
(`pb3_gen.go`), where the field is appended last as number 11 so the existing
numbers stay put.

A genesis file or a store written before the field existed has no value for
it and reads back a zero. Left alone, that zero fails `Validate` at
`InitGenesis`, makes every later auth param proposal panic (`WillSetParam`
revalidates the whole struct), and would make ML-DSA-65 verification free.
`Params.ApplyLegacyDefaults` fills the default in `GetParams`,
`ValidateGenesis` and `InitGenesis`, and the genesis tools that validate
auth params (`gnogenesis params set`, gnoe2e's genesis overrides) call it
too, so they accept the genesis files the node accepts. It can change no
replayed result: no block before this change can hold an ML-DSA-65 key.

## Alternatives considered

- **No new param, reuse the secp256k1 cost.** One less field, but the two
  costs would be tied for no reason, and governance could not tune one alone.
- **A cost proportional to message length.** Verification hashes the message
  once with SHAKE256, which is a small part of the work at transaction sizes,
  and the size term already grows with length.
- **Insert the field beside the other costs.** Harmless to the store, but it
  renumbers fields 6 to 10 of the binary `Params` encoding for no gain.

## Consequences

- An ML-DSA-65 transaction costs about 20 times an ed25519 one in ante gas,
  almost all of it bytes. Wallets must raise `gas-wanted` accordingly.
- A 7-of-7 multisig of ML-DSA-65 keys, the most the default `TxSigLimit`
  allows, carries about 37 KB of keys and signatures, about 370 000 gas of
  size, well inside the default `Block.MaxTxBytes` of 1 MB
  (`MaxBlockTxBytes`). `MaxTotalKeys` (14) bounds key count, not bytes, so a
  chain lowering `Block.MaxTxBytes` should check this shape.
- When a signature fails, the ante handler verifies it a second time against
  the legacy sign payload, for one charge. That predates this PR and holds for
  every key type; for ML-DSA-65 it means a refused signature costs two
  verifications, about 0.4 ms on the slower machine above, for 1400 gas plus
  its 5 KB of size gas. 1400 does not price that in, as 590 does not for
  ed25519.
- While the activation switch `mldsa65_enabled` is off (the default, see the
  LAWS ADR), an ML-DSA-65 key is refused before this cost is charged and
  before any verification runs. The ante handler aborts, so its state
  writes, the fee deduction included, are discarded; the gas it reports
  covers the size and the account reads, not `SigVerifyCostMLDSA65`.
