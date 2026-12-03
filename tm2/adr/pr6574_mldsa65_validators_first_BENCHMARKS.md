# Benchmarks: post-quantum signatures for accounts and validators

Go benchmarks only, no external dependency. They run unchanged on this branch
and, for the crypto and ante parts, on #6537 once the files are copied there.

```sh
go test ./tm2/pkg/crypto/mldsa65/ -run '^$' -bench 'BenchmarkScheme' -benchmem
go test ./tm2/pkg/bft/types/      -run '^$' -bench 'BenchmarkCommit$' -benchtime 2s
go test ./tm2/pkg/sdk/auth/       -run '^$' -bench 'BenchmarkAnteAccountTx'
```

| Benchmark | File | Measures |
|---|---|---|
| `BenchmarkSchemeSign`, `BenchmarkSchemeVerify` | `tm2/pkg/crypto/mldsa65/schemes_bench_test.go` | ns/op, B/op, signature and amino pubkey bytes, for ed25519, secp256k1, ML-DSA-65 and a hybrid 2-of-2 multisig (ed25519 + ML-DSA-65), on a 128-byte message |
| `BenchmarkCommit` | `tm2/pkg/bft/types/mldsa65_validators_test.go` | `VerifyCommit` time, commit bytes, empty block bytes carrying the commit, validator set bytes, for N in {4, 30, 100, 150} and all ed25519, half and half, all ML-DSA-65 |
| `BenchmarkAnteAccountTx` | `tm2/pkg/sdk/auth/sig_schemes_bench_test.go` | ante handler time and tx bytes for a one-signer account tx, DeliverTx mode, with no signature gas so every scheme pays the same price rule |

## First results

lyra, Intel Xeon Silver 4114 @ 2.20GHz (40 threads), linux/amd64, go1.25.9,
2026-12-03. One run each, default benchtime; treat differences under 10% as
noise.

### Sign and verify, 128-byte message

| Scheme | sign ns/op | verify ns/op | verify B/op | sig bytes | pubkey bytes (amino) |
|---|---:|---:|---:|---:|---:|
| ed25519 | 40 275 | 88 700 | 0 | 64 | 55 |
| secp256k1 | 110 768 | 216 775 | 744 | 64 | 58 |
| ML-DSA-65 | 441 013 | 188 578 | 33 282 | 3 309 | 1 977 |
| hybrid 2-of-2 | 1 137 267 | 344 055 | 40 910 | 3 385 | 2 062 |

### Commit per block

| N | keys | VerifyCommit ms | commit bytes | block bytes | valset bytes |
|---:|---|---:|---:|---:|---:|
| 4 | ed25519 | 0.35 | 892 | 989 | 525 |
| 4 | half | 0.64 | 7 384 | 7 481 | 4 373 |
| 4 | ML-DSA-65 | 0.91 | 13 876 | 13 973 | 10 145 |
| 30 | ed25519 | 2.72 | 6 222 | 6 319 | 3 257 |
| 30 | half | 5.04 | 54 912 | 55 010 | 32 117 |
| 30 | ML-DSA-65 | 6.43 | 103 602 | 103 700 | 62 901 |
| 100 | ed25519 | 8.98 | 20 508 | 20 606 | 10 607 |
| 100 | half | 17.49 | 182 908 | 183 006 | 106 807 |
| 100 | ML-DSA-65 | 24.61 | 345 138 | 345 236 | 204 931 |
| 150 | ed25519 | 13.38 | 30 758 | 30 856 | 15 857 |
| 150 | half | 25.57 | 274 358 | 274 456 | 162 081 |
| 150 | ML-DSA-65 | 31.98 | 517 711 | 517 809 | 306 381 |

An ML-DSA-65 commit signature costs about 3 450 bytes against 205 for
ed25519. `MaxBlockOverheadBytes` is 131 072, so an all-ML-DSA-65 set passes
it at about 37 validators (see the ADR).

### Account tx through the ante handler

| Key | ante ns/op | ante B/op | tx bytes | gas without signature cost |
|---|---:|---:|---:|---:|
| ed25519 | 663 092 | 71 699 | 211 | 1 711 331 |
| secp256k1 | 776 598 | 72 676 | 214 | 1 711 454 |
| ML-DSA-65 | 987 685 | 173 887 | 5 381 | 1 822 675 |
| hybrid 2-of-2 | 1 289 823 | 199 389 | 5 542 | 1 826 920 |

The gas column includes the store writes of the test keeper, which dominate;
the difference between rows is the tx size charge (10 gas per byte). Tx bytes
agree with #6537's gas ADR (210 and 5 380). Ante time is mostly the store,
not the signature.

## Next benchmarks, not run

- [ ] Vote gossip bandwidth per validator per height, ed25519 vs ML-DSA-65,
      on a local multi-node net.
- [ ] Block time with 150 validators, all ML-DSA-65, with realistic latency.
- [ ] Remote signer (tmkms or gnokms) sign latency for a 3309-byte vote.
- [ ] Light client header verification over a trust period with valset
      changes.
- [ ] Fast sync throughput: blocks carry 518 KB of commit each at 150
      validators.
- [ ] The same tables on #6537's branch with its `SigVerifyCostMLDSA65`, to
      price the account side with real gas.
