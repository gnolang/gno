# PR #XXXX: Gas cost of a Falcon-512 signature

## Context

The ante handler charges, per transaction, its bytes at `TxSizeCostPerByte`
(default 10), and per signature a flat verification cost by key type:
`SigVerifyCostED25519` (590), `SigVerifyCostSecp256k1` (1000). A Falcon-512
key needs its own flat cost, and the field must not break params stored before
it existed.

## Decision

Add `SigVerifyCostFalcon512`, default **590**, settable by governance through
`auth:p:sig_verify_cost_falcon512` and validated positive like the others.
Same storage and legacy handling as #6537: appended last in `auth.Params`
(amino field 11), filled by `Params.ApplyLegacyDefaults` in `GetParams`,
`ValidateGenesis`, `InitGenesis` and the genesis tools, so a zero from an older
genesis or store reads as the default.

### The value

`VerifyBytes` on one 128-byte message, one core (`-cpu 1`), same machine, same
run, Intel Xeon Silver 4114, go1.25.9, medians of 6 runs. ML-DSA-65 is
circl v1.6.1 exactly as #6537 calls it, measured from a scratch module that
is not part of this PR.

| key | verify | relative to ed25519 |
|---|---|---|
| ed25519 | 92 us | 1.00 |
| secp256k1 | 228 us | 2.48 |
| Falcon-512 | 58 us | 0.63 |
| ML-DSA-65 | 126 us | 1.37 |

A second run on the same machine, noisier, gave 124, 281, 77 and 130 us. In
both runs Falcon-512 verification was the fastest of the four. Scaling 590 by
0.63 would give about 370; this PR keeps the ed25519 figure as a floor instead,
so no key is cheaper to verify than the cheapest existing key, and the margin
absorbs platforms where the pure-Go NTT runs slower relative to ed25519's
assembly. Governance can lower it with a measurement.

### What the size already charges

Every signature carries its public key, so a Falcon-512 signer adds 897 + 666
bytes. Ante gas = 10 x tx bytes + verification cost; tx bytes measured with
the auth test environment's one-message tx:

| key | tx bytes | ante gas | size share |
|---|---|---|---|
| ed25519 | 210 | 2 690 | 78% |
| secp256k1 | 213 | 3 130 | 68% |
| Falcon-512 | 1 684 | 17 430 | 97% |
| ML-DSA-65 (#6537) | 5 380 | 55 200 | 97% |

As in #6537, bytes dominate, so the size param, not the flat cost, decides
what a PQ signature costs. Falcon-512 is about 6.5 times an ed25519
transaction in ante gas, against about 20 times for ML-DSA-65. Store gas for
the key kept on the account (897 bytes instead of 1952) is on top, priced by
the store's per-byte costs.

## Alternatives considered

- **370, the measured ratio**: defensible, but cheaper than ed25519 per
  signature, on one machine's measurement.
- **Reuse `SigVerifyCostED25519`**: one less field, but ties the two together
  and governance could not tune Falcon-512 alone. The same reason #6537 gave.
- **A cost proportional to message length**: verification hashes the message
  once with SHAKE256; the size term already grows with length.

## Consequences

- A 7-of-7 multisig of Falcon-512 keys carries about 11 KB of keys and
  signatures, about 110 000 gas of size, against about 37 KB for ML-DSA-65.
- When a signature fails, the ante handler verifies it a second time against
  the legacy sign payload, for one charge. That predates this PR and holds for
  every key type; at 58 us per verification it costs less than for ed25519.
- While `falcon512_enabled` is off, a Falcon-512 key is refused before this
  cost is charged and before any verification runs.
