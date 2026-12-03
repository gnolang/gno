# PR #XXXX: Falcon-512 compared with ML-DSA-65 (#6537)

## Context

#6537 and this PR add the same opt-in account key type, gated the same way,
with different primitives. gnolang/gno#6572 collects the decision. This ADR
puts the numbers and the non-numeric differences side by side. Measurements
are from `prXXXX_falcon512_gas_cost.md` (Intel Xeon Silver 4114, one core,
go1.25.9).

## Comparison

| | ed25519 | secp256k1 | Falcon-512 (this PR) | ML-DSA-65 (#6537) |
|---|---:|---:|---:|---:|
| standard | RFC 8032 | SEC 2 | FIPS 206, **not published** | FIPS 204, final Aug 2024 |
| NIST category | n/a | n/a | 1 | 3 |
| public key | 32 B | 33 B | 897 B | 1952 B |
| signature | 64 B | 64 B | 666 B | 3309 B |
| key + signature per signer | 96 B | 97 B | 1563 B | 5261 B |
| one-signer test tx | 210 B | 213 B | 1684 B | 5380 B |
| verify (median) | 92 us | 228 us | 58 us | 126 us |
| `SigVerifyCost` default | 590 | 1000 | 590 | 1400 |
| ante gas, one-signer tx | 2 690 | 3 130 | 17 430 | 55 200 |
| sign, expanded key | 41 us | 110 us | 620 us | 71 us |
| key generation from seed | fast | fast | 9 ms | fast |
| Go library | stdlib | btcec | pornin/go-fn-dsa v0.3.0 | cloudflare/circl v1.6.1 |

## Where Falcon-512 wins

- **Bytes on chain**: 30% of ML-DSA-65's per-signer bytes, so about a third of
  the ante gas, of block space, of account storage and of mempool bandwidth.
  Since size is 97% of the ante gas of either, this is the cost that matters.
- **Verification**: faster than ML-DSA-65 and than ed25519 here, integer-only,
  no constant-time requirement (all inputs are public).
- **Multisig headroom**: a 7-of-7 Falcon-512 multisig is about 11 KB, against
  about 37 KB.

## Where ML-DSA-65 wins

- **Standard maturity**: FIPS 204 is final; FIPS 206 is unpublished, and
  go-fn-dsa says outright that its encoding is a guess that will break. A
  Falcon-512 type merged now pins a pre-standard encoding forever, or needs a
  second type when FIPS 206 lands. `docs/LAWS.md:131`'s 5-year clock has not
  started for FN-DSA.
- **Library maturity**: circl is maintained by a team and deployed in
  production TLS; go-fn-dsa is one author's prototype, however expert.
- **Signing simplicity, which is the wallet problem**: ML-DSA signing is
  integer arithmetic with rejection sampling, straightforward to make
  constant-time. Falcon signing samples a discrete Gaussian over a tree
  (ffSampling) with 64-bit floating point. Constant-time floating point is
  hard: native FPUs on many microcontrollers are absent or variable-time, so
  hardware wallets must emulate IEEE-754 doubles in constant time (go-fn-dsa
  ships such an emulation, slower), and timing or power leaks of the Gaussian
  sampler have been demonstrated in the literature against naive
  implementations. Key generation is also heavier (9 ms here, solving the
  NTRU equation), and the 1281-byte expanded signing key or a rebuild from
  seed on every signature is a real cost on a Ledger-class device. No
  mainstream hardware wallet ships Falcon signing today, to our knowledge.
- **Security category**: ML-DSA-65 is category 3; Falcon-512 is category 1.
  Falcon-1024 (category 5, 3073 B per signer) would close that gap and still
  be 58% of ML-DSA-65's bytes.

## Same in both

The activation switch, the gate points (gas consumer, multisig at any depth,
session keys, genesis replay), legacy param defaults, the governance txtar,
the hybrid 2-of-2 path, the coordinated-upgrade requirement, the relation to
`docs/LAWS.md` and the migration story. Only the primitive, the library and
the cost value differ. This PR additionally domain-separates
`GenPrivKeyFromSecret` (omarsy's fourth #6537 point); #6537 can take the same
change.

## Recommendation for the comparison

Neither is ready to enable on gno.land before the Cryptography Committee
rules. If chain cost is the deciding factor and the Committee accepts a
pre-standard encoding behind the switch, Falcon-512 (or Falcon-1024 for
category parity) is the better fit for accounts. If standard maturity and
hardware-wallet signing are, ML-DSA-65 is, and ML-DSA-44 (2420 B signatures,
category 2) is worth a third data point. A middle path is to merge neither
type now and land the shared scaffolding (switch, gate, legacy defaults, bool
param helper) once, so whichever primitive wins is a small package on top.
