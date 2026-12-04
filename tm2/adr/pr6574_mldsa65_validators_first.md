# PR #XXXX: ML-DSA-65 validator keys, a validators-first alternative to #6537

## Context

#6537 adds ML-DSA-65 (FIPS 204) as an account key and leaves validator keys
for later (piece 4 of `tm2/adr/pr6537_pq_account_migration.md`). A review
asked why: a forged validator signature can double-sign, fork light clients
and bridges, or halt the chain, which is worse than one drained account. This
PR is the other order, built so the two can be compared on numbers. It is not
meant to merge as is.

`docs/LAWS.md` (upstream master `67e7dbf08`) treats the two separately. The
Validators part of the roadmap (`LAWS.md:134-152`) asks for "pluggable
quantum proof cryptography" in Tendermint2 with NT,LLC, and notes that
validator keys "must remain secure even after public key exposure"
(`LAWS.md:138`), which every consensus key is by construction: it is in the
genesis and in every valset update. Any new primitive needs the Cryptography
Committee's approval (`LAWS.md:156`), and a replacement must keep the old and
new keys "both required" for 7 years (`LAWS.md:166-171`).

**Approval status: none.** No Cryptography Committee has reviewed ML-DSA-65,
circl v1.6.1, or this integration, and NT,LLC has not approved this change to
Tendermint2. This PR claims neither.

## Decision

1. **Key type.** `tm2/pkg/crypto/mldsa65` is copied from #6537 at
   `3fca366d7` (cherry-picking was not clean: its commits also touch the auth
   module). Same encoding, golden vectors and circl version, so the two PRs
   cannot disagree on bytes.
2. **Known, off by default.** ML-DSA-65 joins `validatorPubKeyTypeURLs`, the
   set of types a chain *may* allow. `DefaultValidatorParams` stays ed25519
   only, and a chain allows ML-DSA-65 only by listing its type URL in the
   genesis `ValidatorParams.PubKeyTypeURLs`. That list is the existing gate:
   `InitChainer` refuses a genesis validator of an unlisted type,
   gno.land's `EndBlocker` whole-rejects a `valset:proposed` that adds one,
   and tm2's `validateValidatorUpdates` refuses it again. No new param.
3. **Re-keying uses the existing path.** A validator moves to an ML-DSA-65
   key by a `valset:proposed` that removes its ed25519 entry and adds the new
   key with the same power. The address changes, since it is derived from the
   key. No new message.
4. **Consensus bounds.** `MaxSignatureSize` becomes 3309 (it was 64), so
   `Vote` and `Proposal` `ValidateBasic` accept an ML-DSA-65 signature, and
   the vote channel's receive capacity grows from 1024 to 4333 bytes to carry
   one. This is a loosened safeguard and holds for every chain, allow-list or
   not; see Consequences.

Tests: a mixed set of two ed25519 and two ML-DSA-65 validators signs
precommits, reaches +2/3, and produces a commit that verifies, survives an
amino round trip, and fails with one tampered ML-DSA-65 signature; vote size
bounds; consensus params validation; the EndBlocker re-key, accepted with the
type listed and whole-rejected without; an ML-DSA-65 genesis validator, booted
when listed and refused when not; the bech32 round trip of a 1952-byte key
through `valset:proposed` parsing.

## Out of scope, written down

- **Remote signer (tmkms, gnokms).** `privval` and the upstream signer
  config pin ed25519 (`AllowedKMSPubKeys`, the signer's own connection key).
  Measured with tmkms 0.15.0 over a Unix socket (https://github.com/gnolang/gno/pull/6574#issuecomment-7390154015): with ed25519 the
  remote path is not slower (0.42 ms node-side vote sign against 0.99 ms
  locally, same block time). For ML-DSA-65 it breaks on key type, not size:
  tmkms softsign has no ML-DSA key, the privval `PublicKey` oneof has only
  ed25519 and secp256k1 (`PubKeyFromProto` stops the node at start), and
  tmkms checks that a signature is 64 bytes. A signed-vote response grows
  from about 195 B to 3.4 KB, under the 10 KB limit in
  `privval/upstream/protoio.go`. gnokms (amino, 1 MiB limit) is the shorter
  path. A remote signer adds one round trip per sign, which does not grow
  with the validator set. A hardware KMS may not support ML-DSA-65 at all.
- **Key generation.** Done: `gnoland secrets init --key-type mldsa65`
  writes an ML-DSA-65 `priv_validator_key.json` that the local signer loads
  and signs with, and `secrets get` and `secrets verify` read it. The default
  stays `ed25519`. Still open: the remote signers, tmkms and gnokms, above.
- **p2p SecretConnection.** The handshake is X25519 plus an ed25519 node key.
  A validator with an ML-DSA-65 consensus key still has a classical node
  identity and a classically protected transport. Replacing the handshake
  (ML-KEM plus a PQ node key) is the harder half, and the one an attacker
  with a quantum computer would use to impersonate peers.
- **Light clients and bridges.** A light client verifying a header verifies
  the commit: for 150 ML-DSA-65 validators that is 518 KB and about 32 ms per
  header on the reference machine, against 31 KB and 13 ms for ed25519
  (BENCHMARKS.md). The validator set itself grows from 16 KB to 306 KB.
- **The 7-year hybrid rule.** A validator here replaces ed25519 with
  ML-DSA-65, which `LAWS.md:166-171` does not allow for an unproven
  primitive. The compliant shape is a hybrid consensus key, ed25519 and
  ML-DSA-65 both required. tm2 has a candidate: a 2-of-2
  `PubKeyMultisigThreshold` as the validator key, whose signature is 3385
  bytes. It needs its own allow-list entry, a `MaxSignatureSize` for the
  multisig encoding and the evidence path reviewed for it. Next step.
- **Evidence.** `DuplicateVoteEvidence` carries two votes and the pubkey,
  about 9 KB for ML-DSA-65. `MaxEvidenceBytes` (484) is referenced nowhere
  outside its definition today, so nothing breaks, but it is no longer true.

## Comparison with #6537

| | #6537 accounts first | this PR, validators first |
|---|---|---|
| Protects first | one account at a time, opt-in, hybrid only | consensus safety: no forged votes, double-signs, light client forks |
| Who must act | each user, wallet and hardware wallet | each validator operator, plus KMS vendors |
| Consensus cost | none | commit +3.2 KB per ML-DSA validator per block, VerifyCommit about 2.4x at 150 validators |
| Tx cost | ML-DSA tx 5.4 KB vs 0.2 KB, about 20x ante gas, almost all size | none |
| Rollout risk | per account; an ante bug refuses txs | chain-wide; a commit or gossip bug halts the chain |
| External deps | wallets, Ledger | tmkms or gnokms, p2p handshake, light clients, bridges |
| Governance gate | auth params, default off, Committee | genesis allow-list, default off, Committee and NT,LLC (`LAWS.md:142-148`) |
| LAWS.md shape | hybrid by default (`:131`, `:166`) | standalone today, hybrid key is the next step |

Neither replaces the other: #6537 hedges accounts with no consensus cost; this
PR hedges consensus and pays for it in every block.

## Alternatives considered

- **A new `mldsa65_validators_enabled` param.** The genesis allow-list
  already is that switch, enforced in three places; a second one could
  disagree with it.
- **Keep `MaxSignatureSize` at 64 and check size per key type.**
  `ValidateBasic` has no access to the validator set, so the bound would move
  into `VoteSet.AddVote`, after decoding. Cleaner for chains that never
  enable ML-DSA-65; left open for review.
- **Raise `MaxBlockOverheadBytes` now.** See Consequences: it changes which
  consensus params validate, for every chain. Left to measurement and review.

## Consequences

- **Every chain** now accepts a 3309-byte signature in a vote or proposal
  before verification, and buffers 4333 bytes per vote message instead of
  1024. A peer can make a node decode larger votes; the signature still fails
  verification against an ed25519 validator. The connection-wide receive
  budget (`defaultMaxRecvBufferBytes`, 20 MB) is unchanged and its test
  passes.
- **Block overhead.** `MaxBlockOverheadBytes` (128 KB) is sized for "roughly
  780 validators" at about 167 bytes each. An ML-DSA-65 commit signature costs
  about 3450 bytes, so an all-ML-DSA-65 set passes the allowance at about 37
  validators, a half-and-half set at about 70. Past that, a `MaxTxBytes`-sized
  tx no longer fits beside the commit, the starvation case the constant's
  comment describes. A chain must not list ML-DSA-65 for more validators than
  that until the allowance scales with the set. This is the first blocker
  before any real use.
- Gossip: every vote is about 3.4 KB instead of about 0.2 KB, for every
  round, to every peer. Measured on running networks of 4, 10 and 30
  validators (https://github.com/gnolang/gno/pull/6574#issuecomment-7383139863): vote bytes sent per node grow about 15x, CPU per node
  about 3.8x and block time 8% at 30, and the consensus WAL write rate
  follows the gossip. This, more than the commit size, is the cost
  validators-first has to answer before real use. Vote traffic follows peers
  per node, not the validator count (https://github.com/gnolang/gno/pull/6574#issuecomment-7390154015): a node receives each vote from
  about 0.9 of its peers. At 30 validators, ~10 peers instead of a full mesh
  cut ML-DSA-65 vote traffic about 3x (5.09 to 1.77 MB per node per height)
  for +4% block time against ed25519, with no missed precommit; a ring costs
  +55%. Loopback only, so real link latency adds to each hop. A bounded peer
  count is therefore a workable gossip story. Aggregation was not tested.
- **Re-keying needs a sign-state reset.** A live move from ed25519 to
  ML-DSA-65 and back works through `valopers.UpdateSigningKey` with no missed
  block, but a node whose key changed refuses to start until its sign state is
  reset (`state signature verification failed using signer public key`),
  seen on the devnet (https://github.com/gnolang/gno/pull/6574#issuecomment-7383139863); the rotation used 400 to 490 M gas. The node
  must reset its privval sign state when the key changes, and the operator
  runbook must do it together with the key.
