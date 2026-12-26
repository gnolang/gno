# onyx-1 upgrades

Every binary onyx has run, one row per version. Onyx runs mainnet's code and takes every mainnet release first, as a release candidate on the same commit, so each row here mirrors a row of [mainnet's ledger](../mainnet.gno.land/UPGRADES.md), except a candidate whose release mainnet skips (see Notes). The source of truth is [`upgrades.json`](./upgrades.json) (format: [`misc/deployments/upgrades/upgrades.schema.json`](../upgrades/upgrades.schema.json), rules in `gno.land/pkg/upgrades`); the table below is generated from it and never edited by hand:

```shell
go run ./misc/deployments/upgrades render misc/deployments/onyx.gno.land   # after editing upgrades.json
go run ./misc/deployments/upgrades check  misc/deployments/onyx.gno.land   # what CI runs
```

A candidate's entry is added once onyx's nodes run it, after the halt for a coordinated upgrade, and a fresh node has synced from genesis to the tip, ending on it: a supervisor reading this ledger installs a rolling release from its entry, and follows the entries to sync a new node (see [`RELEASING.md`](../../../RELEASING.md)). Everything an entry records is known by then: the halt height and the proposal once the proposal has executed, the halt time once the chain has halted, the image digest and binaries once CI has built the release. A cell reads *(pending)* only for a fact that has not happened yet.

- **To run a node today:** the version in the last row with no *(pending)* cell, pinned — the native binary from its release page (checksums in `binaries`), or `ghcr.io/gnolang/gno/gnoland:<version>`. Never a floating tag. Configuration: [`VALIDATOR.md`](./VALIDATOR.md).
- **Joining from genesis:** run `v1.7.1-rc.1`, with `GNOROOT` at a checkout of the same tag or its container image, from genesis up to `v1.8.0-rc.1`'s halt height, then `v1.8.1-rc.1` up to `v1.9.0-rc.2`'s halt height, then `v1.9.0-rc.2` up to `v1.10.0-rc.1`'s halt height, then `v1.10.0-rc.1`. `v1.8.0-rc.1` and every later release refuse transactions in a non-canonical encoding, which earlier blocks hold, so they cannot replay them; `v1.9.0-rc.2` starts on the chain's state only at its own halt, and `v1.10.0-rc.1` cannot replay the blocks before its own. Up to `v1.8.0-rc.1`'s halt height, the node also stops at each earlier halt height below (the historical governance halts fire during replay too): restart it with `v1.7.1-rc.1`, which satisfies every earlier `halt_min_version`. Verified on 2026-12-14: a fresh node synced from genesis to the tip this way, onto `v1.9.0-rc.2` after its halt, as ones did on 2026-11-17 with `v1.8.0-rc.1` and on 2026-12-02 with `v1.8.1-rc.1`, and on 2026-12-25 onto `v1.10.0-rc.1` after its halt.
- **How a coordinated upgrade works** (halt height, `halt_min_version`, what the node refuses): [`gno.land/cmd/gnoland/UPGRADES.md`](../../../gno.land/cmd/gnoland/UPGRADES.md).
- A version runs the blocks from its own row's halt height + 1 (1 for genesis) up to and including the next row's halt height. A *rolling* row is a patch with no halt: it can serve the same blocks as the row before it. Halt time is the block time of the halt block.

<!-- BEGIN GENERATED (gno.land/pkg/upgrades) -->
| Version | Commit | Halt height | Halt time (UTC) | halt_min_version | GovDAO proposal | gnoland image digest |
|---|---|---|---|---|---|---|
| [v1.5.0](https://github.com/gnolang/gno/releases/tag/v1.5.0) | [e75fef82c](https://github.com/gnolang/gno/commit/e75fef82c02876a4df92ad6e325c5479b9532168) | genesis | 2026-09-28T00:00:00Z | — | — | `sha256:6ae099c2828c…` |
| [v1.5.1-rc.1](https://github.com/gnolang/gno/releases/tag/v1.5.1-rc.1) | [07e44776c](https://github.com/gnolang/gno/commit/07e44776c26187830b7dcbd2454991b5a1960378) | rolling | — | — | — | `sha256:231eedbda83b…` |
| [v1.6.0-rc.1](https://github.com/gnolang/gno/releases/tag/v1.6.0-rc.1) | [c868ccab1](https://github.com/gnolang/gno/commit/c868ccab1f93f0542a4c10a9d9b49b6fabcc0d98) | 445000 | 2026-10-16T12:51:52Z | `v1.6.0-rc.1` | [#33](https://onyx.testnets.gno.land/r/gov/dao:33) | `sha256:4286ffcd805f…` |
| [v1.7.0-rc.1](https://github.com/gnolang/gno/releases/tag/v1.7.0-rc.1) | [e4c2e7d9f](https://github.com/gnolang/gno/commit/e4c2e7d9fe0f6f7aeeda54885ca1fe5cea991319) | 754000 | 2026-10-29T12:38:27Z | `v1.7.0-rc.1` | [#35](https://onyx.testnets.gno.land/r/gov/dao:35) | `sha256:76d132a22044…` |
| [v1.7.1-rc.1](https://github.com/gnolang/gno/releases/tag/v1.7.1-rc.1) | [83431a7f0](https://github.com/gnolang/gno/commit/83431a7f0261882541a8a8dcf1643e6f246bbbe5) | rolling | — | — | — | `sha256:e0cafdf68313…` |
| [v1.8.0-rc.1](https://github.com/gnolang/gno/releases/tag/v1.8.0-rc.1) | [fc79041f4](https://github.com/gnolang/gno/commit/fc79041f4cd1a7b3ed4b316dc5ac14162eb78730) | 1203400 | 2026-11-17T12:53:51Z | `v1.8.0-rc.1` | [#39](https://onyx.testnets.gno.land/r/gov/dao:39) | `sha256:27f37b245fa4…` |
| [v1.8.1-rc.1](https://github.com/gnolang/gno/releases/tag/v1.8.1-rc.1) | [296f29ac3](https://github.com/gnolang/gno/commit/296f29ac3a70e2110bdc84c0975aa43625b31132) | rolling | — | — | — | `sha256:cc008b47b781…` |
| [v1.9.0-rc.2](https://github.com/gnolang/gno/releases/tag/v1.9.0-rc.2) | [fc88fda08](https://github.com/gnolang/gno/commit/fc88fda087bf7cc548bf725bde006feff7643ce9) | 1861500 | 2026-12-14T19:12:57Z | `v1.9.0-rc.2` | [#52](https://onyx.testnets.gno.land/r/gov/dao:52) | `sha256:8ff695e26fe0…` |
| [v1.10.0-rc.1](https://github.com/gnolang/gno/releases/tag/v1.10.0-rc.1) | [0b32dcfaf](https://github.com/gnolang/gno/commit/0b32dcfaf72d7bd000599e5d4461e1c4c082ccde) | 2118000 | 2026-12-25T16:49:42Z | `v1.10.0-rc.1` | [#57](https://onyx.testnets.gno.land/r/gov/dao:57) | `sha256:81585069edba…` |
<!-- END GENERATED -->

Notes

- Onyx launched on `v1.5.0`, the version mainnet was running on launch day, with no release candidate: there was no new code to rehearse. Since `v1.5.1`, the row here names the candidate onyx actually ran (`v1.5.1-rc.1`), and mainnet's names the final tag on the same commit.
- `v1.6.0-rc.1` has no counterpart in mainnet's ledger: mainnet skips `v1.6.0` and takes its changes with `v1.7.0`.
