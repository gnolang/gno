# gnoland-1 upgrades

Every binary the gno.land mainnet runs or has run, one row per version. The source of truth is [`upgrades.json`](./upgrades.json) (format: [`misc/deployments/upgrades/upgrades.schema.json`](../upgrades/upgrades.schema.json), rules in `gno.land/pkg/upgrades`); the table below is generated from it and never edited by hand:

```shell
go run ./misc/deployments/upgrades render misc/deployments/mainnet.gno.land   # after editing upgrades.json
go run ./misc/deployments/upgrades check  misc/deployments/mainnet.gno.land   # what CI runs
```

A coordinated upgrade's entry is added after the halt, and a rolling release's when it is promoted on the agreed switch day, before the nodes switch: a supervisor reading this ledger installs a rolling release from its entry (see [`RELEASING.md`](../../../RELEASING.md)). Everything an entry records is known by then: the halt height and the proposal once the proposal has executed, the halt time once the chain has halted, the image digest and binaries once CI has built the release. A cell reads *(pending)* only for a fact that has not happened yet.

- **To run a node today:** the version in the last row with no *(pending)* cell, pinned — the native binary from its release page (checksums in `binaries`), or `ghcr.io/gnolang/gno/gnoland:<version>`. Never a floating tag. Configuration: [`VALIDATOR.md`](./VALIDATOR.md).
- **Joining from genesis:** run `v1.7.1`, with `GNOROOT` at a checkout of the same tag or its container image, from genesis up to `v1.8.0`'s halt height, then `v1.8.1` up to `v1.9.0`'s halt height, then `v1.9.0` up to `v1.10.0`'s halt height, then `v1.10.0`. `v1.8.0` and every later release refuse transactions in a non-canonical encoding, which earlier blocks hold, so they cannot replay them; `v1.9.0` starts on the chain's state only at its own halt, and `v1.10.0` cannot replay the blocks before its own. Up to `v1.8.0`'s halt height, the node also stops at each earlier halt height below (the historical governance halts fire during replay too): restart it with `v1.7.1`, which satisfies every earlier `halt_min_version`. Verified on 2026-11-13: `v1.7.1` alone replays gnoland-1 from genesis identically (gnoreplay, 1,518,277 blocks); and on onyx, a fresh node synced to the tip on the candidates built from the same commits: `v1.7.1-rc.1`, then `v1.8.0-rc.1`, on 2026-11-17, `v1.7.1-rc.1`, then `v1.8.1-rc.1`, on 2026-12-02, and `v1.7.1-rc.1`, then `v1.8.1-rc.1`, then `v1.9.0-rc.2`, on 2026-12-14, and `v1.7.1-rc.1`, then `v1.8.1-rc.1`, then `v1.9.0-rc.2`, then `v1.10.0-rc.1`, on 2026-12-25.
- **How a coordinated upgrade works** (halt height, `halt_min_version`, what the node refuses): [`gno.land/cmd/gnoland/UPGRADES.md`](../../../gno.land/cmd/gnoland/UPGRADES.md).
- A version runs the blocks from its own row's halt height + 1 (1 for genesis) up to and including the next row's halt height. A *rolling* row is a patch with no halt: it can serve the same blocks as the row before it. Halt time is the block time of the halt block.

<!-- BEGIN GENERATED (gno.land/pkg/upgrades) -->
| Version | Commit | Halt height | Halt time (UTC) | halt_min_version | GovDAO proposal | gnoland image digest |
|---|---|---|---|---|---|---|
| [v1.2.0](https://github.com/gnolang/gno/releases/tag/v1.2.0) | [9c8eb132e](https://github.com/gnolang/gno/commit/9c8eb132e483d6fd324d92c193e629ad65a98a37) | genesis | 2026-09-12T15:00:00Z | — | — | `sha256:4b161a2b5d5f…` |
| [v1.3.0](https://github.com/gnolang/gno/releases/tag/v1.3.0) | [31b6650a1](https://github.com/gnolang/gno/commit/31b6650a100d9baf14e7669f8f0df924f1f841e0) | 36300 | 2026-09-14T09:17:06Z | *(not set)* | [#0](https://gno.land/r/gov/dao:0) | `sha256:897a5c0f75e6…` |
| [v1.4.0](https://github.com/gnolang/gno/releases/tag/v1.4.0) | [00417a1be](https://github.com/gnolang/gno/commit/00417a1be97b9a311d9669ae7aa9585b277ee594) | 113000 | 2026-09-17T13:24:04Z | *(not set)* | [#5](https://gno.land/r/gov/dao:5) | `sha256:a41395a8cf39…` |
| [v1.5.0](https://github.com/gnolang/gno/releases/tag/v1.5.0) | [e75fef82c](https://github.com/gnolang/gno/commit/e75fef82c02876a4df92ad6e325c5479b9532168) | 162200 | 2026-09-19T10:37:10Z | *(not set)* | [#7](https://gno.land/r/gov/dao:7) | `sha256:6ae099c2828c…` |
| [v1.5.1](https://github.com/gnolang/gno/releases/tag/v1.5.1) | [07e44776c](https://github.com/gnolang/gno/commit/07e44776c26187830b7dcbd2454991b5a1960378) | rolling | — | — | — | `sha256:810c3d57395d…` |
| [v1.7.0](https://github.com/gnolang/gno/releases/tag/v1.7.0) | [e4c2e7d9f](https://github.com/gnolang/gno/commit/e4c2e7d9fe0f6f7aeeda54885ca1fe5cea991319) | 1183000 | 2026-10-30T09:04:35Z | `v1.7.0` | [#15](https://gno.land/r/gov/dao:15) | `sha256:6145f2bebebe…` |
| [v1.7.1](https://github.com/gnolang/gno/releases/tag/v1.7.1) | [83431a7f0](https://github.com/gnolang/gno/commit/83431a7f0261882541a8a8dcf1643e6f246bbbe5) | rolling | — | — | — | `sha256:2476951bf2a1…` |
| [v1.8.0](https://github.com/gnolang/gno/releases/tag/v1.8.0) | [fc79041f4](https://github.com/gnolang/gno/commit/fc79041f4cd1a7b3ed4b316dc5ac14162eb78730) | 1651500 | 2026-11-18T13:16:54Z | `v1.8.0` | [#19](https://gno.land/r/gov/dao:19) | `sha256:770f5b8012b3…` |
| [v1.8.1](https://github.com/gnolang/gno/releases/tag/v1.8.1) | [296f29ac3](https://github.com/gnolang/gno/commit/296f29ac3a70e2110bdc84c0975aa43625b31132) | rolling | — | — | — | `sha256:f7cc58ed7073…` |
| [v1.9.0](https://github.com/gnolang/gno/releases/tag/v1.9.0) | [fc88fda08](https://github.com/gnolang/gno/commit/fc88fda087bf7cc548bf725bde006feff7643ce9) | 2300800 | 2026-12-15T09:16:26Z | `v1.9.0` | [#22](https://gno.land/r/gov/dao:22) | `sha256:fb3eb5c4a6ec…` |
| [v1.10.0](https://github.com/gnolang/gno/releases/tag/v1.10.0) | [0b32dcfaf](https://github.com/gnolang/gno/commit/0b32dcfaf72d7bd000599e5d4461e1c4c082ccde) | 2546700 | 2026-12-26T09:15:36Z | `v1.10.0` | [#26](https://gno.land/r/gov/dao:26) | `sha256:7acbb1effdee…` |
<!-- END GENERATED -->

Notes

- `v1.3.0`, `v1.4.0` and `v1.5.0` were tagged after the fact, on 2026-09-22. At each halt, validators pulled the `chain-mainnet` image current at the time (`ran_as` in `upgrades.json`): the same code as the `:v1.x.0` images, reporting an unparseable version.
- `halt_min_version` is *(not set)* for those three halts: the proposals set no floor. From `v1.7.0` on, every halt proposal names the version.
- `v1.6.0` is tagged, but mainnet never ran it: its changes reach mainnet with `v1.7.0`.
- `v1.9.0` is the first release that carries [#6208](https://github.com/gnolang/gno/pull/6208): it refuses deploys that bind a builtin name or `cur`, and 33 packages in this chain's history did (scanned to height 1,333,139). It replays genesis, but not the blocks that admitted them, which is one reason **Joining from genesis** runs `v1.8.1` up to `v1.9.0`'s halt height.
