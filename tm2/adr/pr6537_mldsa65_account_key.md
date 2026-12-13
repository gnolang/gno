# PR #6537: ML-DSA-65 as an account key type

## Context

Every account key tm2 accepts, ed25519 and secp256k1, rests on the elliptic
curve discrete logarithm problem. A break of ECDLP, by cryptanalysis or by a
quantum computer running Shor's algorithm, exposes the private key behind
every public key on chain, which is every account that has signed once. Since
`ante.go` now requires the public key in every signature after height 0, that
means every account that has ever sent a transaction. There is no key type a
user can move funds to today that does not share that assumption.

This ADR records the key type. The companion ADRs record the rest:

- `pr6537_mldsa65_library.md`: why circl, and not the standard library.
- `pr6537_mldsa65_gas_cost.md`: the new auth param, its value and its
  compatibility with params already stored.
- `pr6537_mldsa65_laws_relation.md`: what this does and does not do for
  `docs/LAWS.md`'s quantum roadmap.
- `pr6537_pq_account_migration.md`: how existing accounts and validator keys
  could move, Proposed, not implemented.

## Decision

Add `tm2/pkg/crypto/mldsa65`, a `crypto.PubKey` and `crypto.PrivKey` pair for
ML-DSA-65 (FIPS 204, security category 3).

- `PubKeyMLDSA65` is the 1952-byte packed public key as a fixed array, the
  same shape as `PubKeyEd25519`, so amino and genproto2 encode it as one
  `bytes` field. Any 1952 bytes unpack to a key, so decoding never fails on
  content; a key nobody holds simply never verifies.
- `PrivKeyMLDSA65` is the 32-byte FIPS 204 seed, expanded on each use. That is
  the storage form FIPS 204 recommends and keeps keyring entries small.
- The address is `tmhash.SumTruncated` of the raw public key, like the other
  types, so it stays 20 bytes and every address-keyed path is untouched.
- `Sign` is hedged (`randomized = true`: circl reads 32 bytes from
  `crypto/rand` into the per-signature seed), the FIPS 204 default, with an
  empty context string. Unlike ed25519, two signatures of the same message
  differ; see "Signatures are not deterministic" below. `VerifyBytes` rejects
  any signature that is not exactly 3309 bytes before calling the verifier,
  and verifies hedged and deterministic signatures alike, so the signing mode
  is a wallet choice, not a chain rule.
- The type registers under its own amino package path and is listed in
  `misc/genproto2`, whose generated output is committed. `tm2/pkg/std`
  blank-imports it beside ed25519 and secp256k1, so any binary that decodes a
  `std.Tx` or a `BaseAccount` (indexers, archive tools) can decode the key.
- `DefaultSigVerificationGasConsumer` charges a new param,
  `SigVerifyCostMLDSA65`, per ML-DSA-65 signature, including each one inside
  a `PubKeyMultisigThreshold`.
- **Activation.** The type ships disabled behind a second param,
  `MLDSA65Enabled` (`auth:p:mldsa65_enabled`), false by default and appended
  last in `auth.Params` (amino field 12). `ApplyLegacyDefaults` leaves it
  alone: false is the intended value for params written before it. While it is
  false, `DefaultSigVerificationGasConsumer` refuses, with
  `std.ErrInvalidPubKey` and before charging verification gas, an ML-DSA-65
  key and any multisig holding one at any depth, signed or not; and
  `MsgCreateSession` refuses one as a session key. A chain enables it at
  genesis or by a GovDAO param proposal. Why it is off by default: the LAWS
  ADR, line 156.

Once enabled, no other path changes: an ML-DSA-65 key works wherever a
`crypto.PubKey` is accepted for an account, a session key or a multisig
constituent.

### Signatures are not deterministic

Hedged signing means the same key signing the same sign bytes twice gives two
different, equally valid signatures. Even a wallet that picks the
deterministic variant cannot make signatures unique, since the verifier
accepts hedged ones from anyone else holding the key. Hedged is chosen over
deterministic because FIPS 204 makes it the default and it resists the fault
and side-channel attacks that target a repeatable per-signature seed; it
changes no consensus code. Rules that follow, for node code and clients alike:

- Compare the signed payload (`std.Tx.GetSignBytes`, i.e. chain id, account
  number, sequence, fee, msgs, memo), never the signature bytes, to decide
  whether two signed txs are "the same".
- A re-signed tx is a different tx: its encoding, and so its tx hash, mempool
  cache key and indexer key, change. A client that re-signs on retry must track
  the new hash, or look the tx up by signer and sequence.
- Replay safety comes from the account sequence in the sign bytes, not from
  signature uniqueness: once one signature for sequence n is committed, any
  other signature for n fails verification against sequence n+1.

The audit for this PR found no tm2 or gno.land code that keys on, dedups or
caches by account signature bytes: the mempool cache and the tx indexer key on
the full tx bytes, multisig and `gnokey sign` match signatures by public key,
and no test assumed `Sign` is repeatable. `TestSignIsRandomized` and the
re-signed case in `TestAnteHandlerMLDSA65` pin this. Consensus votes still
compare signature bytes (`VoteSet.addVote`), which is sound only because
validators stay ed25519 and the remote signer replays its last signature for
the same height, round and step; a PQ validator key (#6574) would need to keep
that property.

## Alternatives considered

- **ML-DSA-44** (category 2): 1312-byte keys and 2420-byte signatures, about
  30% smaller, with a smaller security margin than the elliptic curve keys it
  backs up are usually credited with.
- **ML-DSA-87** (category 5): 2592-byte keys and 4627-byte signatures, about
  40% larger. It is what the NSA's CNSA 2.0 suite mandates for US national
  security systems; ML-DSA-65 is the middle parameter set most general
  deployments pick. Adding a second type later is the same small package, so
  this choice is reversible. Reviewers who weigh the NSA guidance more should
  say so before merge.
- **SLH-DSA (SPHINCS+)**: weaker assumptions (hash functions only), but
  signatures of 7.8 to 49 KB and slow signing. It is the better fit for a
  rarely used recovery key, see the migration ADR, not for every transaction.
- **Falcon (FN-DSA)**: 897-byte keys and 666-byte signatures, but signing
  needs constant-time floating point, which is hard on hardware wallets, and
  FIPS 206 is not final.
- **A composite key type** (ed25519 plus ML-DSA in one key, both required):
  what `docs/LAWS.md` asks for during a testing period, see the LAWS ADR. A
  2-of-2 `PubKeyMultisigThreshold` of the two already expresses it with no new
  type and no new verification rule; the codec parity test covers that shape.

## Consequences

- A fresh address derived from an ML-DSA-65 key can hold funds that stay safe
  if ECDLP falls, as long as ML-DSA-65 itself holds.
- An existing account cannot move to the new type in place: its address is the
  hash of its curve key. It must send its funds to a new address. See the
  migration ADR.
- gnokey has no ML-DSA-65 keyring support in this PR. Signing needs a client
  that builds the key with this package. Adding a keyring entry type is
  follow-up work.
- Wallet requirement, for that follow-up: when one mnemonic yields both
  halves of a hybrid, they must come from separate derivation domains, so a
  leak of one half's seed reveals nothing of the other. ed25519 and secp256k1
  derive from SHA-256(secret) with no prefix; `mldsa65.GenPrivKeyFromSecret`
  prefixes `mldsa65.SecretDomain`, and `TestGenPrivKeyFromSecretDomain` fails
  if the two seeds ever coincide. A wallet using an HD path must likewise give
  the ML-DSA-65 key its own path or purpose, never reuse the curve key's
  child seed, and carry a regression test that derives both halves from one
  mnemonic and checks they are unrelated.
- Validators, the p2p handshake and the remote signer stay ed25519.
  `ValidatorParams.PubKeyTypeURLs` does not list the new type, and
  `tm2/pkg/bft/types/params.go` would reject it if a genesis did.
- Consensus: the type and the params are new, so this ships in a
  coordinated, height-gated binary upgrade. The registration is live before
  any param is set and changes the result of a tx carrying an ML-DSA-65 key
  (decode error before, ante refusal after), hence the results hash; see
  "Coordinated rollout" in the LAWS relation ADR for the pre-ship checklist.
- Every node must decode and verify the same bytes. `TestGolden` pins the
  derived key, the address and one signature made once by circl v1.6.1
  (`testdata/golden_sig.hex`, the deterministic variant's output, so its
  SHA-256 is the value pinned before signing became hedged), which must keep
  verifying, so a dependency bump that changes them fails in CI.

## Testing

- `tm2/pkg/crypto/mldsa65`: sign and verify, tampered signature, wrong length,
  wrong key, golden vector (pinned signature verifies, a fresh hedged one
  differs and verifies), the same message signed twice gives different bytes
  that both verify, address derivation, amino binary, JSON and bech32 round
  trips through the interfaces.
- `tm2/pkg/crypto/parity_test.go`: genproto2 parity for both types and for a
  hybrid 2-of-2 multisig of ed25519 and ML-DSA-65.
- `tm2/pkg/sdk/auth`: an ML-DSA-65 tx through the ante handler (stores the
  key, charges the param once, refuses the same tx re-signed at the same
  sequence (new signature bytes and tx hash, valid signature, stale
  sequence), refuses a tampered signature); a hybrid 2-of-2
  of ed25519 and ML-DSA-65 through the ante handler (both signatures needed,
  both costs charged); the gas consumer's table, params validation and the
  legacy default for genesis and stored params.
- Activation switch, `tm2/pkg/sdk/auth`: with the switch off, a single
  ML-DSA-65 signer, a key already stored on the account (with and without the
  key restated in the signature), a hybrid multisig whether or not its
  ML-DSA-65 leaf signed, and an ML-DSA-65 session key at creation and at use
  are all refused with no verification gas; the same cases pass once it is
  on. `TestMLDSA65EnabledParam` covers the default, a genesis exported before
  the field, a genesis that enables it, and a params-store write.
- `gno.land/pkg/integration/testdata/governance_mldsa65_enabled.txtar`: a
  GovDAO proposal through `r/sys/params` enables it and survives a restart; a
  proposal carrying a string instead of a bool fails to execute.
