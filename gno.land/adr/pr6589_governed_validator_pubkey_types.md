# Govern the validator public key types

## Context

The validator key-type allow-list, `ValidatorParams.PubKeyTypeURLs`, is fixed at genesis. Admitting another signing algorithm on a running chain requires a genesis fork. The post-quantum work in #6572 and #6574 and the Ethereum bridge work in #6375 both need a chain to admit a type after its nodes learn to verify it.

This is the pluggable path #6572 asks about in its eighth question: the binary adds a type to the known set, and the chain admits it by proposal. Which types a binary understands and which types a chain permits become separate decisions.

The allow-list lives in three places. tm2 validates validator updates against its consensus state. BaseApp memoizes a copy and restores it from the main store's `consensus_params` key. The `node:valset:pubkey_types` mirror lets realms check registrations and key rotations. Changing one copy alone admits a registration the chain cannot apply, or returns a validator update that tm2 rejects.

## Decision

GovDAO writes an ordered list of amino type URLs to `node:p:validator_pubkey_types` through `NewSetValidatorPubKeyTypesRequest`. A nonempty request must contain distinct known types and keep the type of every positive-power entry in `node:valset:current`, which records the latest accepted set including changes not yet in effect. An empty request cancels a pending change and leaves the effective list alone.

EndBlock compares the request with the effective list in order, since tm2 hashes the amino encoding. A difference yields one ABCI validator-params update and an internal write to the mirror. BaseApp validates the merged params, writes them into the block's deliver cache and publishes the new memo. Commit persists params and mirror together. tm2 merges the same response into consensus state. A repeated request produces no further update and stays inspectable.

Conflicts in one block fail in the second transaction. A contraction checks the pending set when `valset:dirty` is set. A valset proposal checks its positive-power changes against the effective list and any nonempty request. Realm changes such as signing-key rotations roll back with the failed transaction. EndBlock keeps a whole-proposal rejection as a fallback.

| Height | Effect |
| --- | --- |
| H | Governance executes. EndBlock checks validator changes against H's list and, when emitting a change, against the requested list. |
| H+1 | The new list is effective. A valoper may register the new type and a valset proposal may add its validator. |
| H+3 | A validator added at H+1 first signs. tm2 applies validator deltas two heights after EndBlock. |

Registration and consensus admission open at the same height. The mirror a valoper checks is the list consensus enforces, so an operator cannot register a key of a type the chain does not yet accept.

The checks compare validator updates by address and power. They rely on every known type deriving its address from the full public key. A type that kept the address while changing the key would pass unseen and would need key equality in the comparison.

secp256k1 joins the known set. tm2 already signs and verifies accounts with it, so no new cryptography enters. This change builds on #6375, which makes the default list `[secp256k1, ed25519]` (`DefaultValidatorParams`), so a genesis without explicit validator params hashes differently from one read by an ed25519-only binary; a chain that wants ed25519 alone lists it in its genesis. The node keeper and tm2 both parse the compressed curve point before admitting a positive-power secp256k1 update, as they already refuse small-order ed25519 keys. Zero-power removals remain possible. A post-quantum composite type needs its own implementation and review before it joins the known set.

## Alternatives

- A [genesis fork and replay](pr5511_chain_upgrade_genesis_replay.md) changes parameters but rebuilds the chain for each policy decision.
- A separate list of registrable types would let operators register ahead of one activation proposal. One list keeps the mirror equal to what consensus enforces, which is what the mirror exists to guarantee.
- Exposing `node:valset:pubkey_types` to GovDAO would relax the realm's reserved-key guard and let a transaction publish a mirror before consensus applies it.
- A height-gated migration would tie each list and activation height to a binary release.
- A runtime-registrable known set would move a consensus decision out of the reviewed binary.

## Consequences and rollout

Installing the binary on a chain whose genesis lists its validator key types explicitly changes nothing until governance writes the key. Explicit genesis lists are validated, so custom genesis files with duplicate entries that earlier binaries accepted are refused.

Run a [halt_min_version upgrade](pr5368_govdao_halt_height.md) before the parameter proposal. Old binaries panic on the unknown key in WillSetParam and compute a different transaction result. A chain whose sys/params realm predates this change cannot redeploy it and uses `NewSysParamStringsPropRequest(cur, "node", "p", "validator_pubkey_types", urls)`. On a chain carrying the updated realm, only the named factory writes the key. Nodes replaying through activation and restores at a later height need a compatible binary.

Before the first commit, Simulate reads the params InitChain wrote to the main store. Afterward it reads its pinned committed snapshot. Restart loads the persisted main-store value. Block replay consumes the EndBlock response through the existing tm2 path.

Adding the post-quantum composite type later still needs a binary upgrade for the known set. The proposal replaces the fork.

### Forking after activation

`gnogenesis fork generate` copies the source genesis consensus params. Set `consensus_params.Validator.PubKeyTypeURLs` to the list effective at the fork height, and clear the final request or set it to that list so the first EndBlock preserves it. InitChain seeds `valset:current` from the fork-time set, so historical requests and valset proposals skip the live-set and allow-list checks while keeping URL validation. Replay runs without the original EndBlock boundaries, so a history that admitted a type and later removed it may need intermediate mirror values for registrations to replay. Reproducing those transitions is follow-up work.

`gnoland secrets init` generates a secp256k1 validator key by default, #6375's `--validator-key-type` default; `--validator-key-type ed25519` keeps an ed25519 one.
