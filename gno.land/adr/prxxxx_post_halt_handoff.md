# ADR: A governance halt writes a post-halt handoff file

## Context

A process that runs `gnoland` as its child, such as GnoVisor or any similar supervisor, needs to know when the chain has halted at a governance halt height, so that it can stop the child and start the binary the next block needs (#6528). Today it cannot know for sure. On a node at the tip the panic in `BeginBlock` of block `halt_height + 1` is caught by the consensus routine, and the process idles with its RPC up (`gno.land/cmd/gnoland/UPGRADES.md`, "What a halt actually looks like"). In block sync nothing catches it and the process exits with code 2, which any unrecovered panic also produces. Supervisors therefore poll the RPC and wait for a stall, or read the state database offline after an exit.

## Decision

1. When the EndBlocker arms a governance halt at height H, the app writes `upgrade-info.json` in the node's data directory once block H is on disk: `{"version": 1, "chain_id", "halt_height", "halt_min_version"}`. `gnoland.ReadUpgradeInfo` reads it and refuses a format version it does not know.
2. The write happens on the `EventNewBlock` of block H, which the app receives on the node's event switch (`AppOptions.EventSwitch`, which it had never listened on). That event fires only after the app's commit and `SaveState` are written: at the tip, `ApplyBlock` commits, saves the state with `SetSync`, then fires the events; in block sync, the halt makes `NeedsFlushPoint` true, and `FlushPoint` writes the blocks, the state and the app's commits before `FireHeldEvents`. `TestBlockSyncDefersWrites` now checks that no block's event fires before the block, the state and the app commit are on disk.
3. The listener writes only when the app's armed halt height (`BaseApp.HaltHeight`, new getter) equals the block height and the governance param `node:p:halt_height` equals it too. A halt set only in `config.toml` arms the same height but has no version floor and writes no file.
4. At startup, `NewAppWithOptions` writes the file when the committed app height equals `halt_height` (equality: halt params are never cleared after the upgrade) and the file does not already describe this halt: missing, unreadable, or left from an earlier halt. This runs before `checkNodeStartupParams`, so an old binary that the gates refuse still leaves the file. It covers a stop between the commit and the write. In the one case where the app committed H but the node's state record did not (a crash at the tip between the two), the file comes one start ahead of the state record, which the handshake rebuilds from the saved block results. The chain ID comes from the last block header the app loaded (`BaseApp.LastBlockChainID`, new getter).
5. The listener also writes on `EventNewRound` when the app sits at the armed halt height and this process has not written the file yet. This covers a start where the handshake replays H with `ExecCommitBlock`, which fires no events, after the state record for H was already on disk (a crash in block sync's `FlushPoint` between the state and the app writes): the EndBlocker arms the halt during the replay, and consensus fires `EventNewRound` above H.
6. The write is atomic: a temporary file in the same directory, `fsync`, rename, `fsync` of the directory. `tm2/pkg/os.WriteFileAtomic` was not reused because it does not sync the directory.
7. A failed write is logged and changes nothing else. The listener runs inside the consensus routine and never panics.
8. The node never deletes the file. It states a fact about block H; a supervisor records which handoffs it has acted on, since a binary started at H writes a deleted file again. `halt_min_version` is copied as governance set it (the params keeper only checks its type), so a supervisor validates it before it builds a path from it. `ReadUpgradeInfo` refuses a file without a chain ID or a positive halt height.
9. `AppOptions.UpgradeInfoPath` enables the feature. `NewApp` (used by `gnoland start`) sets it to `<data-dir>/upgrade-info.json`; an empty path disables it, which keeps the in-memory node and the integration harness unchanged unless they opt in (`InMemoryNodeConfig.UpgradeInfoPath`).

## Alternatives considered

- **Write at the `BeginBlock(H+1)` panic.** At the tip that code runs only when H+1 is finalized. If H+1 never gets two thirds of the voting power, no file would appear, although H is committed.
- **Write in the app's `Commit` for H.** Too early: the node's state record is saved after `Commit`, and in block sync the app's commit is still held in memory at that point.
- **Exit the process after writing.** This would change the halt path that review chose to keep deterministic (no `osm.Kill()`). The file already gives the supervisor an unambiguous signal to stop the child.
- **Read the committed height from the state database at startup.** It would catch the case where the state record is at H and the app behind it (a crash inside block sync's `FlushPoint`, which writes the app last), but the app constructor has no handle on that database, and opening it a second time would mean a second open of the same Pebble database. The `EventNewRound` check (decision 5) covers that case after the handshake has replayed H instead.

## Consequences

- A supervisor can wait for one file instead of polling the RPC, at the tip and in block sync, for any binary from this one on. Older binaries write nothing, so supervisors keep their RPC fallback for them.
- The upgraded binary starts at committed height H too, and writes the same file if it is missing. The content is the same, so this is harmless.
- Two small getters are added to tm2's `BaseApp`; no consensus, state or app hash change.
- Tests: unit tests for the writer, the reader, the listener (new block and new round) and the startup recovery (missing, current, stale, unreadable); `TestNodeWritesUpgradeInfoAtGovernanceHalt` runs an in-memory node through a real governance halt at the tip, checks the file and that the app does not commit past H, then restarts with the file removed and checks that the refused binary writes it again; `TestBlockSyncDefersWrites` covers the event order in block sync.
