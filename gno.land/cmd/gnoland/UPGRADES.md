# Chain upgrades

This page describes how a gno.land chain moves from one binary — and one state
— to the next: what the chain does on its own, what operators have to do by
hand, and which parts of the design exist today versus which are still only
written down.

## Three kinds of upgrade

| Kind | State-breaking | Coordination needed | How it happens |
|---|---|---|---|
| **Rolling** | No | None | Operators switch binaries whenever convenient. The chain never stops. |
| **Coordinated** | Yes | Halt height | Every node stops at the same block, then restarts on the new binary — replaying history into a fresh genesis if the state format changed. |
| **Hotfix** | Yes | Fully manual | No governance vote. Last resort. |

Only the coordinated path has chain-level machinery behind it. The rest of this
page is about that path.

## Halting the chain

A coordinated upgrade starts by stopping every node at the *same* height, so
each one ends up with byte-identical state for the new binary to start from.

### Setting the halt height

The normal path is governance. The config field is the fallback for the cases
governance cannot reach. Use one **or** the other — never both on the same node;
see [Do not mix the two](#do-not-mix-the-two) below.

#### Chain-wide, via governance

A GovDAO proposal writes the height into chain state, so every node picks it up
on its own and no operator has to touch a config file:

```gno
package main

import (
    "gno.land/r/gov/dao"
    "gno.land/r/sys/params"
)

func main(cur realm) {
    // Betanet's halt: block 704052, binary >= chain/gnoland1.1 to resume.
    // A new halt names a vX.Y.Z release instead.
    preq := params.NewSetHaltRequest(cross(cur), 704052, "chain/gnoland1.1")
    dao.MustCreateProposal(cross(cur), preq)
}
```

This sets two params, readable by anyone:

| Param | Type | Meaning |
|---|---|---|
| `node:p:halt_height` | `int64` | Height to halt at. `0` cancels a scheduled halt. |
| `node:p:halt_min_version` | `string` | Minimum binary version required to restart afterwards. `""` means no version gate. |

```bash
gnokey query params/node:p:halt_height
gnokey query params/node:p:halt_min_version
```

The height must be strictly greater than the height at which the proposal
executes, but nothing enforces a *minimum* notice period — a proposal executing
at height H can legally set H+1.

Nothing has to be cleaned up afterwards. The params stay in state and the node
still resumes, because the arming check fires only on the exact halt height and
that height is behind it by then. (`halt_min_version` does stay in force as a
permanent version floor — see [Restart gates](#restart-gates).)

#### Per node, via config — when governance is not an option

Some halts cannot go through a vote: a local fork or devnet with no GovDAO, a
chain already halted or otherwise unable to execute a proposal, replay tooling,
or an emergency stop on a single node. For those, `halt_height` in `config.toml`
does the same job without chain state:

```bash
gnoland config set halt_height 704052
```

Each operator sets it themselves, which is also its weakness: coordination is
out-of-band, so one operator who misses the message keeps producing blocks.
That is why it is the fallback rather than the default for a network-wide halt.

`gnoland config set` only edits the file. The node reads `halt_height` once at
startup, so a running node has to be restarted before a new value takes effect.

**Clearing it afterwards is required, not just hygiene.** Unlike the governance
params, this value is re-applied at every startup — so once the node has halted
at `halt_height` it cannot resume: the next block is already past the limit, and
`BeginBlock` panics again on the first block it tries to process. Reset it
before restarting:

```bash
gnoland config set halt_height 0
```

### Do not mix the two

The governance param and the config field write the *same* field on the node —
there is one halt height in memory, and whoever writes it last wins. The config
value is applied at every startup; the governance value is applied by the block
that reaches it. A node carrying both halts at the wrong block, in one of two
directions:

- **Config below the governance height.** The node halts at its own value and
  never reaches the agreed one. It stops out of step with the network — exactly
  the divergence the governance halt exists to prevent.
- **Config above the governance height.** Governance wins at the time, but the
  restart re-applies the config value, so the node halts a second time at a
  height nobody voted for.

Both of those failures need a config value that is still in the *future*. A
value the chain has already passed simply blocks the restart, as described
above — loud, and found immediately. What survives unnoticed in a `config.toml`
is a future-dated height, which sits there silently until the halt it causes.

In practice: before a governance halt, every operator should confirm their own
config is clear.

```bash
gnoland config get halt_height   # expect 0
```

### What a halt actually looks like

The block **at** `halt_height` is fully committed. The halt is armed, and the panic fires when the *next* block begins, so the last block the application commits is `halt_height` itself. That next block already exists when the panic fires: consensus has agreed on it and stored it, so the binaries the network runs before the halt decide what block `halt_height + 1` holds. A new binary started on the same data directory executes it from the block store (`Replay last block using real app` in its log). A genesis replay starts the new chain at `halt_height + 1` instead (`InitialHeight`, see [How it works](#how-it-works)), from the transactions up to `halt_height`.

The stop itself is identical whether the halt was scheduled by governance or set
in `config.toml`: each writes the same in-memory halt height, so each reaches the
same check in `BeginBlock`, where the panic is caught by the consensus routine:

```
CONSENSUS FAILURE!!!  err="halt height 704052 reached, node shutting down"  stack=...
```

What differs is the warning you get beforehand.

**A governance halt announces itself at the halt block.** The EndBlocker reads
`node:p:halt_height` on every block and logs when it matches, one block before
the stop:

```
GovDAO halt height reached, will halt after this block  height=704052  halt_height=704052
```

**A config halt announces itself only at startup.** The value is read once when
the node boots, which is where its single log line appears — possibly days
before the halt:

```
Halt height configured  height=704052
```

After that there is nothing until the crash. Nothing runs at the halt block,
because the config path never consults chain state, so no "will halt after this
block" line is ever emitted. If you are watching for a config-driven halt, watch
the height, not the log.

**On a node at the tip, the process does not exit.** `gnoland start` waits on
its signal context, not on consensus health, so the node stops producing blocks while the RPC server
stays up and the process idles. Stop it yourself. Process supervisors configured
to restart on exit will not fire.

That is a deliberate trade, not an oversight. The governance halt originally
called `osm.Kill()`, which sends the node `SIGTERM` and does end the process.
Review replaced it with `BaseApp.SetHaltHeight()` so that both ways of setting a
halt height share one deterministic path with no async signals: every node stops
at the same block because the same check runs during block execution, not because
a signal arrived at some moment. A process that outlives its own halt is the cost
of that guarantee.

The process stays up only on a node at the tip, where the consensus routine catches the panic. A node still catching up through block sync, such as one syncing from genesis across a past halt, has nothing to catch it: the process exits with code 2, so a supervisor configured to restart on exit does fire, and the restarted node carries on past the halt if its binary meets that halt's `halt_min_version`.

### The post-halt handoff file

Neither the idle process nor exit code 2 tells a supervisor for sure that the
chain halted: exit code 2 is any unrecovered panic. A governance halt therefore
also writes `upgrade-info.json` in the node's data directory (`--data-dir`):

```json
{
  "schema_version": 1,
  "chain_id": "gnoland-1",
  "halt_height": 704052,
  "halt_min_version": "v1.9.0"
}
```

- **When.** Once block `halt_height` is on disk: the node writes the file when it
  receives the event for that block, which fires only after the application's
  commit and the node's state record are written, at the tip and in block sync
  alike. If the node stops before writing the file, it writes it at its next
  start, while the application's committed height is still `halt_height`, before
  the restart gates run and before the VM initializes: an old binary that the
  gates refuse, or that fails while initializing, still leaves the file. In that case the node's state record for `halt_height` may still be one
  block behind; the handshake of the first start the gates accept rebuilds it
  from the saved block results. If a start replays `halt_height` itself, the
  node writes the file when consensus starts its first round, or, if block sync
  reaches the halt first and the process exits, at the start after that.
- **How.** Atomically (temporary file, `fsync`, rename, `fsync` of the
  directory), so a reader sees no file or the whole file. A failed write is
  logged and changes nothing else: the halt goes on as described above.
- **What it does not change.** The node still idles at the tip and exits with
  code 2 in block sync. A halt set only in `config.toml` writes no file, and
  `skip_upgrade_height` changes only the restart gates: a node started at
  `halt_height` with it still writes the file if it is missing.
- **Lifetime.** The node never deletes the file; it states a fact about block
  `halt_height`. At a start while the committed height is `halt_height`, it
  replaces a file that is missing, unreadable or left from an earlier halt. A
  supervisor checks that `chain_id` is the chain it runs, records which
  handoffs it has acted on in its own state, keyed by `chain_id` and
  `halt_height`, and compares the file with that record: deleting the file does not mark it
  consumed, since a binary started at `halt_height` writes it again.
- **Content.** `halt_min_version` is copied from chain state as governance set
  it; it is empty when the halt sets no version floor. A supervisor that builds a
  path or picks a binary from it validates it first.
- **Schema.** `schema_version` numbers the file's format, not a release. A
  later binary may add optional fields that a reader can safely ignore and keep
  `schema_version` 1, so readers ignore fields they do not know. A change that
  breaks existing readers, or a new field a reader must understand to act
  safely (one that cancels or restricts the upgrade), raises it. A node does not
  replace a file a newer binary wrote for the same halt (same `chain_id`,
  `halt_height` and `halt_min_version`) in a newer schema.

`halt_min_version` is a floor: the restart gates accept any release at or
above it. Release artifacts recorded in the halt proposal (proposed in
gnolang/gno#6556) name the exact release governance voted for; they do not turn
the floor into an exact pin. A node that catches up across several halts runs,
for each range of blocks, the release named for the halt that opens it, not the
newest release that meets the floor: a later release may compute those blocks
differently.

Go programs can read it with `gnoland.ReadUpgradeInfo`, which ignores unknown
fields and refuses a `schema_version` it does not know and a file without
`chain_id` or a positive `halt_height`.

The file carries no release artifacts yet. A node catching up across an older
halt exits with code 2 and cannot ask its own RPC which release the halt named,
and another node's RPC returns the latest halt's params, not that one's. Once
gnolang/gno#6556 lands, the file gains optional `halt_image` and
`halt_binaries` fields, which close that gap.

### Restart gates

If `halt_min_version` is set, the node checks the running binary against it at
startup — before any blocks are processed — and refuses to start in two
directions:

- **After the halt** (`lastBlockHeight >= halt_height`): a binary *below* the
  minimum version is refused. This is what keeps a retired binary from resuming
  the chain and diverging from everyone else.
- **Before the halt** (`lastBlockHeight < halt_height`): a binary that *already
  meets* the minimum version is refused. The upgrade binary is for after the
  cut; running it early is the same divergence from the other side.

Both checks are skipped entirely when `halt_height` is `0` or
`halt_min_version` is empty. A halt proposal that leaves the version empty is a
coordinated *pause*, not an upgrade gate.

**The floor is the version operators switch to, above every version the network runs.** A floor the running binary already meets gates nothing and blocks restarts: before the halt the second check refuses every restart of that binary, so the chain stalls short of the halt once validators holding a third of the voting power have tried to restart, and after the halt the first check lets the same binary resume. `misc/govdao-scripts/set-halt.sh` refuses such a floor, comparing it with the version one node, its `REMOTE`, reports; survey the others as described in [Where the binary's version comes from](#where-the-binarys-version-comes-from).

An operator who has already migrated out-of-band can bypass both:

```bash
gnoland config set skip_upgrade_height 704052   # must equal halt_height
```

Set it back to `0` once the node is past `halt_height`: left in place, it also lets a binary below the floor resume the chain.

#### Where the binary's version comes from

The value being compared is the `tm2/pkg/version.Version` variable compiled into
the binary. It is a build-time constant, not something the node reads from
config or chain state, so it is fixed the moment the binary is produced:

| How it was built | Reported version |
|---|---|
| `go build ./gno.land/cmd/gnoland` | `develop` — the hardcoded default, since nothing overrides it |
| `make build.gnoland` on a release tag | the tag, e.g. `v1.2.0`; on a candidate whose final shares its commit, the final, unless `VERSION=vX.Y.Z-rc.N` names the candidate |
| `make build.gnoland` off a tag | `<branch>.<commits>+<hash>`, e.g. `master.3335+bc43a5fb7` |
| `go build -ldflags "-X github.com/gnolang/gno/tm2/pkg/version.Version=..."` | whatever you pass |

The Makefile injects it with `-ldflags -X`, deriving the value from
`git describe --tags --exact-match --match 'v*'` and falling back to the
branch/count/hash form when the commit is not tagged. The `--match` keeps a
launch tag out of the answer: one can sit on a release commit (`chain/mainnet`
is on the same commit as `v1.2.0`), and its name is a string the comparison
below refuses. `chain/mainnet` is lightweight, so `describe` prefers the
annotated `v1.2.0` anyway, as it would an annotated launch tag tagged before
`v1.2.0`; one tagged after would win. The release workflow injects the tag
verbatim for the same reason: a binary built on a release tag has to report
exactly the shape the comparison understands.

Two shapes parse (`meetsMinVersion`, and see [RELEASING.md](../../../RELEASING.md)):

| Shape | Example | |
|---|---|---|
| `vMAJOR.MINOR.PATCH` | `v1.2.0` | the current release shape |
| `chain/gnolandMAJOR.MINOR` | `chain/gnoland1.1` | betanet's retired shape, still parsed because those tags are compiled into binaries that ran that chain |

They order as one line, and a pre-release sorts below the release it leads to,
so `v1.3.0-rc.1` does not satisfy a `v1.3.0` floor.

**Anything that does not parse falls back to exact string equality.** For a
*binary* version that is the intended outcome: `develop` and
`master.3335+bc43a5fb7` satisfy no floor, so a release build passes the gate and
an ad-hoc build of the same code does not. For a *`halt_min_version`* it is a
trap — an unparseable floor such as the bare `chain/mainnet` tag can only be met
by a byte-identical binary version, which refuses the upgraded binary along with
the stale ones and leaves the chain unable to restart. **Name a `vX.Y.Z` tag in a
halt proposal**; `misc/release/cut-release.sh` will not emit one that does not
parse.

To read a version back:

```bash
gnoland version                              # gnoland version: v1.2.0
curl -s localhost:26657/status | grep -i build_version
```

The RPC `/status` endpoint reports it as `result.build_version` (`result.node_info.version` is the p2p protocol version), so you can survey what the rest of the network is running — worth doing before choosing a `halt_min_version` that some validators cannot satisfy, or one that some already meet.

**The halt params are never cleared.** Nothing in the node resets them after a
successful resume, so `halt_min_version` stays in force as a permanent
minimum-version floor for every later restart. That is usually what you want.
To lift it, pass a new proposal with `NewSetHaltRequest(cross(cur), 0, "")`.

## Changing state: genesis replay

Halting and restarting is enough when the new binary can read the old state.
When it cannot, the state has to be rebuilt — and gno.land does that by
**replaying history into a new genesis**, not by transforming the old database
in place.

### How it works

`gnogenesis fork generate` reads the halted chain (an RPC endpoint, a halted
data directory, or a pre-exported archive) and writes a genesis file containing
the full transaction history plus the metadata needed to replay it:

```bash
gnogenesis fork generate \
    --source-txs-data-dir /path/to/halted/gnoland/data \
    --source-genesis-file /path/to/source/genesis.json \
    --halt-height <halt_height> \
    --chain-id gnoland-1 \
    --output genesis.json
```

Pass `--halt-height` after a governance halt. The data directory's block store also holds the next block, `halt_height + 1` (see [What a halt actually looks like](#what-a-halt-actually-looks-like)), whose results are never saved, and without the flag the tool takes it as the halt height: it fails on the missing results when that block carries transactions, and otherwise starts the new chain one block late, at `halt_height + 2`. With the flag it warns that the height is below the block store's tip; that is expected here, since the application state it reads is at the halt height.

On the new chain, `InitChain` replays every historical transaction through the
full ante handler. Three genesis-level fields make that possible:

| Field | Purpose |
|---|---|
| `PastChainIDs` | Chain IDs whose signatures stay valid during replay. Historical txs were signed against the source chain and cannot be re-signed. |
| `InitialHeight` | The new chain's first block. Set to `halt_height + 1`, so block numbering continues instead of restarting at 1. |
| `GasReplayMode` | `strict` (default) meters historical txs with the new VM's gas rules; `source` bypasses metering so txs that changed cost still reproduce their original outcome. |

At the end of replay the node emits a report counting each transaction as `ok`,
`ok_gas_differs`, `failed`, or `skipped_failed`, with a warn line per failure.

A new chain ID is **not** required. `PastChainIDs` may contain the current chain
ID, which is the right shape for a fork that changes state without changing the
chain's external identity.

### Expressing the migration

Since replay re-executes the original history, anything the upgrade *adds* is
expressed as extra input to genesis rather than as code in the node:

| Flag | What it does |
|---|---|
| `--migration-tx FILE` | Appends transactions to the end of `appState.Txs`, after all historical replay. Repeatable. This is where new deploys, param changes, and data seeding go. |
| `--patch-realm PKGPATH=SRCDIR` | Rewrites a genesis-mode `addpkg` transaction in place with files from `SRCDIR`. The only way to land a realm code change as part of a fork, since you cannot re-`addpkg` a path that already exists. |
| `--patch-txs FILE` | Patches specific historical transactions, matched by block height and signer. |

Two helpers build `--migration-tx` inputs: `gnogenesis fork valoper-seed` (from
a CSV of validators) and `gnogenesis fork addpkg` (from local package
directories). `gnogenesis fork test` boots the result in-process as a smoke
test before you ship it, and `gnogenesis fork inspect` prints a provenance
report over a finished genesis — how many transactions came from history, from
migration files, and from patches, and why.

### Known limits

- Fork genesis files are large — roughly 192 MB for a chain halted at height
  ~704k, since they carry the whole transaction history.
- The RPC source retries each height across its endpoints for up to three
  cycles, 500 ms apart, and has no resume: an error that outlasts the retries
  aborts the fetch. Prefer `--source-txs-data-dir` against a halted data
  directory.
- All transactions are held in memory during generation, so very large chains
  can exhaust RAM.

### Worked examples

The deployment scripts are the real reference, and they are considerably more
detailed than this page:

- [`misc/deployments/test13.gno.land/gen-genesis.sh`](../../../misc/deployments/test13.gno.land/gen-genesis.sh)
  — the fullest example, including `--migration-tx` for valoper seeding

## What does not exist

Worth stating plainly, because the design documents describe more than the code
implements:

- **There is no migrate function or upgrade-handler framework.** A binary
  cannot register a migration keyed to `halt_min_version` and have the node run
  it on resume. `halt_min_version` gates startup and does nothing else. The
  idea was raised in review on
  [#5368](https://github.com/gnolang/gno/pull/5368) and deferred; the follow-ups
  that would have built it were closed unmerged, and
  [#5377](https://github.com/gnolang/gno/pull/5377) (`gnoland start --migrate`,
  which rebuilds app state by re-executing the block store in place) is still
  open. Migration happens on the new chain during replay, not in the binary
  that halted.
- **`skip_upgrade_height` is narrower than its name suggests.** It was added to
  skip a migrate function for operators who had already migrated out-of-band.
  With no migrate function, it only bypasses the two version checks.

## A coordinated upgrade, end to end

1. Agree the halt height, leaving room for the proposal to be voted and
   executed.
2. Pass a GovDAO `NewSetHaltRequest(cross(cur), H, minVersion)` proposal.
   Operators should confirm `halt_height` is unset in their own `config.toml`;
   a future-dated value there halts the node at the wrong block — early if it is
   below H, or a second time after the upgrade if above.
3. The chain commits block H and stops. Operators stop the idle processes.
4. **If the state format did not change**: restart on the new binary. It must
   satisfy `minVersion`. The chain continues at H+1.
5. **If it did change**: run `gnogenesis fork generate --halt-height H` against
   a halted data directory, add `--migration-tx` / `--patch-realm` for anything the upgrade
   introduces, verify with `gnogenesis fork test`, distribute the new
   `genesis.json`, and start the new binary against it. Replay rebuilds state
   and the chain produces its first fresh block at `InitialHeight`.

## Reference

| Topic | Where |
|---|---|
| Halt params, arming, startup checks | [`gno.land/adr/pr5368_govdao_halt_height.md`](../../adr/pr5368_govdao_halt_height.md) |
| Genesis replay, tx metadata, fork tooling | [`gno.land/adr/pr5511_chain_upgrade_genesis_replay.md`](../../adr/pr5511_chain_upgrade_genesis_replay.md) |
| `InitialHeight` in consensus and the block store | [`tm2/adr/pr5511_initial_height.md`](../../../tm2/adr/pr5511_initial_height.md) |
| Manual test plan for the halt mechanism | [Testing the halt height feature](UPGRADES-TESTING.md) |
| Node configuration and operation | [`README.md`](README.md) |

## Canonical transaction encoding

A transaction is identified by the hash of its bytes while its signatures
cover the sign doc, so a node that accepts more than one amino encoding of a
transaction accepts the same transaction under more than one hash
(gnolang/gno#6404). Releases that include the enforcement accept only the
canonical encoding, in `CheckTx` and `DeliverTx` alike.

This is state-breaking and ships as a coordinated upgrade. Blocks produced
before its halt height may hold other encodings of the same transactions and
are replayed by the earlier binaries, per the ledger contract above; the
enforcing release only ever runs its own block range. Schedule the halt only
once the clients in use emit the canonical form: Go tools built after #6399,
`amino-ts` 0.2.1 or later (gnolang/amino-ts#2, #4); the ts-proto clients
already do. Every master-key transaction from an older Go client carries a
written-out zero session address and is refused.
