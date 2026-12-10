# Benchmarks: composite secp256k1 + ML-DSA-65 validator keys

The benchmark files are #6574's, with the composite built on secp256k1 and a
`secp256k1-mldsa65` row added to the scheme benchmarks.

```sh
go test ./tm2/pkg/crypto/mldsa65/ -run '^$' -bench 'BenchmarkScheme' -benchmem
go test ./tm2/pkg/bft/types/      -run '^$' -bench 'BenchmarkCommit$' -benchtime 20x
go test ./tm2/pkg/sdk/auth/       -run '^$' -bench 'BenchmarkAnteAccountTx'
```

| Benchmark | File | Measures |
|---|---|---|
| `BenchmarkSchemeSign`, `BenchmarkSchemeVerify` | `tm2/pkg/crypto/mldsa65/schemes_bench_test.go` | ns/op, B/op, signature and amino pubkey bytes, for ed25519, secp256k1, ML-DSA-65, the composite and a 2-of-2 multisig (ed25519 + ML-DSA-65), on a 128-byte message |
| `BenchmarkCommit` | `tm2/pkg/bft/types/secp256k1mldsa65_validators_test.go` | `VerifyCommit` time, commit bytes, empty block bytes carrying the commit, validator set bytes, for N in {4, 30, 100, 150} and all ed25519, half and half, all composite |
| `BenchmarkAnteAccountTx` | `tm2/pkg/sdk/auth/sig_schemes_bench_test.go` | account-side ante cost per scheme, kept from #6574; not run here, the composite is not an account key |

## Results

Apple M4 Pro, darwin/arm64, go1.25.9, 2026-12-08. One run each; treat
differences under 10% as noise. Not comparable with #6574's tables, which
were measured on a Xeon Silver 4114; the last section compares the two
composites on this machine.

### Sign and verify, 128-byte message

| Scheme | sign ns/op | verify ns/op | verify B/op | sig bytes | pubkey bytes (amino) |
|---|---:|---:|---:|---:|---:|
| ed25519 | 14 088 | 28 775 | 0 | 64 | 55 |
| secp256k1 | 42 717 | 86 461 | 744 | 64 | 58 |
| ML-DSA-65 | 160 937 | 87 628 | 33 282 | 3 309 | 1 977 |
| secp256k1 + ML-DSA-65 composite | 288 989 | 172 695 | 34 256 | 3 373 | 2 019 |
| 2-of-2 multisig, ed25519 + ML-DSA-65 | 450 420 | 119 154 | 40 855 | 3 385 | 2 062 |

ML-DSA-65 signing time depends on the key and message (rejection sampling),
so sign figures of different keys are not comparable to better than a factor
of a few. Verification time does not have that spread.

### Commit per block, `-benchtime 20x`

| N | keys | VerifyCommit ms | commit bytes | block bytes | valset bytes |
|---:|---|---:|---:|---:|---:|
| 4 | ed25519 | 0.12 | 888 | 985 | 525 |
| 4 | half composite | 0.42 | 7 508 | 7 605 | 4 457 |
| 4 | composite | 0.72 | 14 128 | 14 225 | 10 355 |
| 30 | ed25519 | 0.88 | 6 192 | 6 289 | 3 257 |
| 30 | half composite | 3.26 | 55 842 | 55 940 | 32 747 |
| 30 | composite | 5.31 | 105 522 | 105 620 | 64 203 |
| 100 | ed25519 | 2.92 | 20 608 | 20 706 | 10 607 |
| 100 | half composite | 10.32 | 186 108 | 186 206 | 110 873 |
| 100 | composite | 17.66 | 351 608 | 351 706 | 209 173 |
| 150 | ed25519 | 4.38 | 30 758 | 30 856 | 15 857 |
| 150 | half composite | 15.49 | 279 158 | 279 256 | 165 273 |
| 150 | composite | 26.39 | 527 408 | 527 506 | 312 723 |

A composite commit signature costs about 3.5 KB against 205 bytes for
ed25519. `MaxBlockOverheadBytes` is 131 072, so an all-composite set passes it
at about 37 validators, as in #6574. Commit bytes vary by a few bytes per
validator between runs and branches, most likely because vote timestamps
are varint encoded.

### Against the ed25519 composite, same machine

#6574 at `c45cd55e2`, same commands, plus a one-off sign and verify loop on a
128-byte message for its composite (not in either branch).

| | ed25519 + ML-DSA-65 (#6574) | secp256k1 + ML-DSA-65 |
|---|---:|---:|
| verify, one signature | 116 702 ns | 172 695 ns |
| VerifyCommit, N=30, half composite | 2.21 ms | 3.26 ms |
| VerifyCommit, N=30, composite | 3.56 ms | 5.31 ms |
| VerifyCommit, N=150, half composite | 11.10 ms | 15.49 ms |
| VerifyCommit, N=150, composite | 17.93 ms | 26.39 ms |
| commit bytes, N=150, composite | 527 322 | 527 408 |
| valset bytes, N=150, composite | 312 270 | 312 723 |

The loop is the same in both branches: `BenchmarkCommit` is unchanged except
for the composite key type, with the same N, the same split and the same
`-benchtime`. Verification is about 1.5x slower with secp256k1, which is the
ECDSA to ed25519 ratio (86 µs against 29 µs) on top of an unchanged ML-DSA-65
verification. Sizes are equal: the signature has the same length and the
public key is one byte longer.

## Not measured here

The running-network results on #6574 (vote gossip per node, block time,
bounded peers, gnokms, live re-key; measured by louis14448) used the ed25519
composite. Vote and commit sizes are identical for this composite, so the
bandwidth results carry over; block time and CPU should be re-measured, since
verification is slower.
