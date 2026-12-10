# PR #XXXX: Falcon-512 (FN-DSA-512) as an account key type

## Context

Every account key tm2 accepts, ed25519 and secp256k1, rests on the elliptic
curve discrete logarithm problem (ECDLP). A break of ECDLP, by cryptanalysis
or by a quantum computer running Shor's algorithm, exposes the private key of
every account that has ever signed, since `ante.go` requires the public key in
every signature after height 0.

PR #6537 proposes ML-DSA-65 (FIPS 204) as an opt-in post-quantum account key.
This PR is the same feature with Falcon-512, the NTRU-lattice scheme NIST is
standardising as FN-DSA (FIPS 206), suggested by Alex Megalokonomos for its
compact signatures and simple integer-only verification. The two PRs are meant
to be compared side by side (gnolang/gno#6572), not both merged. This PR does
not depend on #6537.

Companion ADRs:

- `pr6573_falcon512_library.md`: why `github.com/pornin/go-fn-dsa`, and the
  encoding it pins.
- `pr6573_falcon512_gas_cost.md`: the new auth param, its measured value.
- `pr6573_falcon512_laws_relation.md`: `docs/LAWS.md`, activation, disable
  and recovery, upgrade coordination.
- `pr6573_falcon512_vs_mldsa65.md`: the comparison with #6537.

## Decision

Add `tm2/pkg/crypto/falcon512`, a `crypto.PubKey` and `crypto.PrivKey` pair
for Falcon-512 (degree 512, NIST security category 1).

- `PubKeyFalcon512` is the 897-byte encoded verifying key as a fixed array,
  the same shape as `PubKeyEd25519`, so amino and genproto2 encode it as one
  `bytes` field. Decoding never fails on content; a malformed key simply
  never verifies (`fndsa.Verify` returns false on a bad header or an
  out-of-range coefficient).
- `PrivKeyFalcon512` is a 32-byte seed. Key generation is a pure function of
  the seed (`fndsa.KeyGen` reads exactly 32 bytes), so the expanded 1281-byte
  signing key is rebuilt on each use, about 9 ms. That keeps keyring entries
  small and matches #6537's seed form.
- The address is `tmhash.SumTruncated` of the raw public key, like every other
  type: 20 bytes, every address-keyed path untouched.
- `Sign` is hedged (fresh randomness from `crypto.CReader()` mixed with the
  key and message by the library), over the raw message (pre-hash id 0), with
  an empty context string. `VerifyBytes` rejects any signature that is not
  exactly 666 bytes before calling the verifier.
- `GenPrivKeyFromSecret` hashes a fixed domain string,
  `gno.land/tm2/crypto/falcon512/v1`, before the secret. ed25519's helper
  hashes the bare secret, so one secret never gives an ed25519 key and a
  Falcon-512 key from the same seed (omarsy's fourth #6537 review point).
  `TestGenPrivKeyFromSecretDomainSeparated` is the regression test.
- The type registers under its own amino package path, is listed in
  `misc/genproto2`, and `tm2/pkg/std` blank-imports it beside ed25519 and
  secp256k1, so any binary that decodes a `std.Tx` or a `BaseAccount` can
  decode it.
- `DefaultSigVerificationGasConsumer` charges a new param,
  `SigVerifyCostFalcon512`, per Falcon-512 signature, including each one
  inside a `PubKeyMultisigThreshold`.
- **Activation.** The type ships disabled behind `Falcon512Enabled`
  (`auth:p:falcon512_enabled`), false by default and appended last in
  `auth.Params` (amino field 12). While false, the gas consumer refuses, with
  `std.ErrInvalidPubKey` and before charging verification gas, a Falcon-512
  key and any multisig holding one at any depth, signed or not, and
  `MsgCreateSession` refuses one as a session key. Genesis replay does not
  store a disabled Falcon-512 key on an account. This is the same gate
  #6537 uses, so the two PRs differ only in the primitive.

### Signatures are not deterministic

Hedged signing means the same key signing the same sign bytes twice gives two
different, equally valid signatures (go-fn-dsa `sign.go` mixes 40 bytes read
from the RNG into the nonce seed). Rules that follow, for node code and
clients alike:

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
re-signed case in `TestAnteHandlerFalcon512` pin this. Consensus votes still
compare signature bytes (`VoteSet.addVote`), which is sound only because
validators stay ed25519 and the remote signer replays its last signature for
the same height, round and step; a PQ validator key would need to keep that
property.

### Name: `falcon512`, not `fndsa512`

FIPS 206 is not published, and the library implements its author's guess at
the draft. The bytes this PR pins are therefore not "FN-DSA" in any
standardised sense yet. If the final standard changes the encoding or the
message representative, that ships as a new key type, and `fndsa512` is the
natural name to keep free for it. `falcon512` names the algorithm and the
parameter set people discuss today; the doc comment and `TestGolden` say
exactly which bytes it means.

### Parameter set: 512, not 1024

| | Falcon-512 | Falcon-1024 |
|---|---|---|
| NIST category | 1 | 5 |
| public key | 897 B | 1793 B |
| signature | 666 B | 1280 B |

Falcon-512 is the parameter set with the size advantage this alternative
exists for: its key plus signature (1563 B) is less than half of ML-DSA-44's
signature alone. Category 1 is the level of AES-128, where ML-DSA-65 is
category 3. A reviewer who wants parity with #6537's category should ask for
Falcon-1024: 3073 B per signer, still 41% of ML-DSA-65's 5261 B. Adding it is
the same small package with `logn = 10`.

## Alternatives considered

- **Falcon-1024**: above.
- **Falcon round 3 encoding** (the 2020 NIST submission, what algorand/falcon
  and liboqs implement): no pure-Go verifier exists, see the library ADR.
- **Deterministic signing** (algorand's `Det512` variant): not available in
  the chosen library, and hedged signing is the FN-DSA draft's default.
  Verification is identical either way.
- **A composite key type** (curve plus Falcon in one key): a 2-of-2
  `PubKeyMultisigThreshold` already expresses it, tested here.

## Consequences

- A fresh address derived from a Falcon-512 key can hold funds that stay safe
  if ECDLP falls, as long as Falcon-512 holds.
- An existing account cannot move to the new type in place: its address is
  the hash of its curve key. #6537's `pr6537_pq_account_migration.md` applies
  unchanged to this key type and is not duplicated here.
- gnokey has no Falcon-512 keyring support. Signing needs a client that builds
  the key with this package.
- Validators, the p2p handshake and the remote signer stay ed25519.
- Consensus: the type and two params are new, so this ships in a binary
  upgrade, coordinated, see the LAWS ADR.
- `TestGolden` pins the key derivation, the public key and one signature made
  once by go-fn-dsa v0.3.0 (`testdata/golden_sig.hex`), which must keep
  verifying. A dependency bump that changes any of them fails in CI.

## Testing

- `tm2/pkg/crypto/falcon512`: sign and verify, tampered signature, wrong
  length, wrong key, golden vector (key hash, address, headers 0x09 and 0x39,
  pinned signature, a fresh hedged signature differs and verifies), the same
  message signed twice gives different bytes that both verify, domain
  separation of `GenPrivKeyFromSecret`, address derivation, amino binary,
  JSON and bech32 round trips. `TestGolden` also passes with the
  `fndsa_fp_emu` build tag, which forces integer emulation of the signer's
  floating point.
- `tm2/pkg/crypto/parity_test.go`: genproto2 parity for both types and for a
  hybrid 2-of-2 of ed25519 and Falcon-512.
- `tm2/pkg/sdk/auth`: a Falcon-512 tx through the ante handler (refused while
  disabled with no verification gas; once enabled, stores the key, charges the
  param once, refuses the same tx re-signed at the same sequence (new
  signature bytes and tx hash, valid signature, stale sequence), refuses a
  tampered signature; refused again when disabled, with
  the key restated or taken from the account); a hybrid 2-of-2 (both
  signatures needed, both costs charged, refused while disabled whether or not
  the Falcon leaf signed, nested multisig detected); the session key gate;
  params validation, legacy defaults, `WillSetParam` bool validation.
- `gno.land/pkg/integration/testdata/governance_falcon512_enabled.txtar`: a
  GovDAO proposal through `r/sys/params` enables it and survives a restart; a
  string instead of a bool fails to execute.
