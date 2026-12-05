# PR #6537: Migrating existing accounts and validator keys (Proposed)

Status: **Proposed. Nothing in this ADR is implemented by PR #6537.**

## Context

`pr6537_mldsa65_account_key.md` gives a fresh address a post-quantum key. It
does nothing for the accounts that already exist. Their address is the hash of
an ed25519 or secp256k1 key, and since `ante.go` requires the public key in
every signature, the key of every account that has sent a transaction is on
chain. After an ECDLP break, whoever derives the private key can sign as that
account; the chain cannot tell the owner from the attacker.

Validator keys are a separate track (`docs/LAWS.md:136-148`): they sign votes
continuously, must stay secure after exposure for light clients and slashing,
and are restricted to ed25519 by `ValidatorParams.PubKeyTypeURLs`.

This ADR lays out the pieces a migration needs, in the order they could ship,
and the constraints a review of an earlier plan surfaced. Each piece is its
own PR with its own ADR.

## Proposed pieces

### 1. Hybrid accounts, available with this PR

A 2-of-2 `PubKeyMultisigThreshold` of a curve key and an ML-DSA-65 key is a
new address that needs both signatures. Safe if either scheme holds, and it is
the additive shape `docs/LAWS.md:131,166` asks for. It works today for a user
willing to move funds to a new address. What is missing is client support:
gnokey can build a multisig from keyring entries but has no ML-DSA-65 entry
type.

### 2. Quantum Recovery Commit

The roadmap's main mechanism (`LAWS.md:98-107`): an account registers, while
its curve key is still trusted, a commitment to hash-based one-time keys
(Merkle roots of Lamport or SLH-DSA keys, under two hash families). After a
break, governance disables plain curve signatures, and the owner proves
ownership by revealing a leaf and signing a rotation with it. Security then
rests on hash functions only.

Constraints:

- **The commit must not be replaceable by the key it backs up.** If the curve
  key can overwrite the commit, an attacker who has broken the curve key
  replaces it with their own and the commit protects them. Store the commit's
  registration height; allow replacement only by a signature from one of the
  commit's own leaves, never by the curve key alone.
- **Registration must happen before the break.** A commit registered after
  the curve key is suspect proves nothing, so the deadline is the
  governance decision that freezes plain curve signatures (`LAWS.md:121-123`).
- **Not every account has a seed to derive one from.** A wallet can derive
  the hash-based keys from the BIP39 seed it already holds, so a commit costs
  the user nothing to back up. Ledger accounts need firmware support to
  derive and sign with them. Multisig accounts need one commit per member, or
  a threshold over members' commits. Raw-imported private keys have no seed:
  the owner must back up a new secret, which most will not.

### 3. A rotation message

`MsgRotateKey` (name open): the account keeps its address, its sequence and
its balance, and its stored public key changes to a new one, here an
ML-DSA-65 or hybrid key. Before the break it is signed by the current key;
after it, only through the recovery commit.

Constraints:

- Today an account's address is the hash of its key, and nothing allows them
  to differ: `ante.go` checks `pubKey.Address() == signer` on first use only,
  then compares against the stored key. Rotation breaks the "address is the
  hash of the key" assumption for every reader that recomputes it (indexers,
  explorers, `gnokey` itself).
- **No one-step client path today.** After a rotation, `gnokey maketx` signs
  for the address derived from the key it holds, which is no longer the
  account's address. The client needs a way to sign as an address that is not
  its key's hash before rotation is usable.
- Sessions created under the old key must be revoked by the rotation, or the
  attacker keeps them.

### 4. Validator re-keying

Add ML-DSA-65 (or a successor) to `ValidatorParams.PubKeyTypeURLs` and to
`validatorPubKeyTypeURLs` in `tm2/pkg/bft/types/params.go`, then let a
validator replace its consensus key through `valset:proposed`. A 3309-byte
signature per vote, per validator, per round, grows every commit by
3.2 KB per validator, which needs measurement against block size and gossip
before it is proposed. Remote signers (tmkms) and the p2p handshake
(`SecretConnection`, X25519 plus ed25519) need their own post-quantum
replacement, the handshake being the harder one. This track needs NT,LLC per
`LAWS.md:142-148`.

## Alternatives considered

- **Freeze curve accounts at D-day and let owners claim by social recovery.**
  No cryptographic proof of ownership; turns every account into a governance
  decision.
- **Rotation without a recovery commit.** Works until the break and not after:
  the attacker rotates first.
- **A recovery commit replaceable by the curve key.** Refused above.

## Consequences

- Existing accounts are not protected by PR #6537. Users who want protection
  now can move funds to an ML-DSA-65 or hybrid address once a client supports
  it.
- The recovery commit, not the lattice key, is what the roadmap relies on for
  existing accounts. It is the next piece to design, and it needs the
  Cryptography Committee as much as this PR does.
