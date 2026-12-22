# Joining mainnet as a validator

> Launch: **2026-09-12T15:00:00Z**, chain-id `gnoland-1`. All values below are final.

How to run a full node on **mainnet** and put yourself forward as a validator candidate. This assumes you're comfortable with Go, Docker, and `gnokey` — it only covers what's specific to mainnet.

If you have a question, check the `#technical-start-here` channel on the gno.land [Discord](https://discord.com/invite/gnoland).

The flow:

1. Get the binaries.
2. Download and verify the genesis.
3. Configure your node.
4. Start it and let it sync.
5. Register as a valoper candidate — GovDAO then votes you into the set.

## 1. Binaries

Run the version in the last row of [`UPGRADES.md`](./UPGRADES.md) with no *(pending)* cell — `v1.9.0` in the examples below — and pin it: the binary changes at every coordinated upgrade, and a node refuses to start a newer version before its halt height. A node that starts from genesis begins on `v1.7.1` instead, with `GNOROOT` at a checkout of `v1.7.1` (the node loads the standard libraries from it at genesis, and they differ between tags), switches to `v1.8.1` at `v1.8.0`'s halt height, then to `v1.9.0` at its own; see [Start the node](#4-start-the-node).

**Native binary (recommended for validators).** Download `gnoland` for your platform from the version's [release page](https://github.com/gnolang/gno/releases/tag/v1.9.0) and check it against `CHECKSUMS.txt` there (the same checksums are in `upgrades.json`). It carries the standard libraries itself: it needs no `GNOROOT` and no checkout.

```shell
curl -fsSLO https://github.com/gnolang/gno/releases/download/v1.9.0/gnoland_linux_amd64
curl -fsSLO https://github.com/gnolang/gno/releases/download/v1.9.0/CHECKSUMS.txt
shasum -a 256 gnoland_linux_amd64                   # must match the line in CHECKSUMS.txt
chmod +x gnoland_linux_amd64 && ./gnoland_linux_amd64 version   # must print v1.9.0
```

`v1.9.0`'s `gnoland_linux_amd64` needs glibc 2.34 or newer (Ubuntu 22.04, Debian 12, RHEL 9, Amazon Linux 2023 or later); on an older system, build it from the tag or use the container image. `gnoland_linux_arm64` is static and starts on any Linux.

Or build it from the tag (`git checkout v1.9.0 && make -C gno.land install.gnoland install.gnokey`; `gnoland version` must print `v1.9.0`). Never from `master` or from the branch tip: such a binary reaches no consensus with the network and satisfies no upgrade gate.

**Container image.** `ghcr.io/gnolang/gno/gnoland:v1.9.0` is the same release, built in the image. Weigh what it adds before running a validator on it: a base image you also have to trust, a registry that must be reachable when you restart, a root daemon in the path, and one more way to end up with two instances of your validator signing at once — a restart policy, a `compose up` on a second host, a forgotten container. Double-signing is not punished today; it will be. If you use it: never `latest`, never a restart policy, and mount the two key files (`secrets/priv_validator_key.json` and `secrets/node_key.json`) read-only. Keep `secrets/` itself writable and on persistent storage: the node rewrites `secrets/priv_validator_state.json` there every time it signs, so a read-only `secrets/` stops it signing, and a node that starts without that file has lost its record of what it already signed.

```shell
docker pull ghcr.io/gnolang/gno/gnoland:v1.9.0
docker run --rm ghcr.io/gnolang/gno/gnoland:v1.9.0 version   # must print v1.9.0
```

## 2. Genesis

Download `genesis.json` from the [release page](https://github.com/gnolang/gno/releases/tag/chain%2Fmainnet):

```shell
wget -O genesis.json https://github.com/gnolang/gno/releases/download/chain/mainnet/genesis.json
```

Or the compressed variant (the raw file is ~324 MB):

```shell
wget -O genesis.json.gz https://github.com/gnolang/gno/releases/download/chain/mainnet/genesis.json.gz
gunzip genesis.json.gz
```

Verify its SHA256 — it must match:

```shell
shasum -a 256 genesis.json
# ea22691003130eae3ba975b7d16460706b5d75ce6c04ae82c0c4faeab7de91f0  genesis.json
```

To regenerate the genesis yourself instead of downloading it, see [`README.md`](./README.md).

## 3. Configure your node

Generate a default config and your keys:

```shell
gnoland config init       # writes a default config.toml in your node directory
gnoland secrets init -validator-key-type ed25519   # validator + node keys; this chain's genesis allows ed25519 validator keys only (the default is secp256k1)
```

Then set the following (edit `config.toml`, or use `gnoland config set <key> <value>`).

**Required — chain-wide, must match exactly:**

| Key | Value |
| --- | --- |
| `p2p.persistent_peers` | `g15rcv5yqef3kvnmueqvkyw8y05sd40jz9p3n5su@seed-1.gno.land:26656,g1ck2yeyvvnpl92237gcea0z68jx07a4nnyvuaan@seed-2.gno.land:26656` |
| `application.prune_strategy` | `syncable` |
| `consensus.timeout_commit` | `3s` |
| `consensus.peer_gossip_sleep_duration` | `10ms` |
| `p2p.flush_throttle_timeout` | `10ms` |

**Per node — set to your own values:**

| Key | Value |
| --- | --- |
| `moniker` | a recognizable name for your node |
| `p2p.external_address` | your public `host:26656`, so peers can dial you back |
| `p2p.pex` | `true` for a standalone node |

Running a sentry-node setup instead of a standalone node? See the [Sentry-node architecture](https://github.com/gnolang/gno/blob/master/gno.land/cmd/gnoland/README.md#sentry-node-architecture) section of the `gnoland` README.

**Advised:**

| Key | Value |
| --- | --- |
| `mempool.size` | `10000` |
| `p2p.max_num_outbound_peers` | `40` |

## 4. Start the node

```shell
gnoland start \
  --chainid gnoland-1 \
  --genesis genesis.json \
  --skip-genesis-sig-verification
```

`--skip-genesis-sig-verification` is **required**: some genesis transactions carry placeholder or intentionally-invalidated signatures (e.g. the `names.Enable` call runs with a patched caller), so the node panics on startup without it.

Let the node sync, and wait until it has caught up to the chain tip before the next step. It gets there from genesis or from a snapshot, by hand or with gnovisor.

**From genesis.** The sync stops at every past upgrade. Each coordinated halt in [`UPGRADES.md`](./UPGRADES.md) fires again during replay: the node stops after committing that halt height. Restart it — with the same binary if it satisfies that row's `halt_min_version`, otherwise with that row's version — and it continues. Verified on 2026-09-22: a `v1.5.0` node with this configuration replayed the chain from genesis to the tip (height 251,330) in about two hours, stopping at 36300, 113000 and 162200 and resuming after a plain restart each time, with block ids and app hashes identical to the network's. `v1.8.1`, like `v1.8.0`, cannot replay the blocks before `v1.8.0`'s halt, and `v1.9.0` cannot replay those before its own: sync from genesis on `v1.7.1` with `GNOROOT` at a checkout of `v1.7.1` (or its container image); when the node stops at `v1.8.0`'s halt height, restart it on `v1.8.1`, and when it stops at `v1.9.0`'s, on `v1.9.0`. Verified on onyx with the candidates built from the same commits, on 2026-11-17 for `v1.8.0`, on 2026-12-02 for `v1.8.1` and on 2026-12-14 for `v1.9.0`. If a restart lands between a halt proposal's execution and its halt height while your binary already satisfies that halt's version, the node refuses to start; set `skip_upgrade_height` to that height in `config.toml` for that one restart, or use the previous version until the height. Set it back to `0` once the node is past that height: it bypasses both upgrade gates, so left in place it also lets a binary below that row's `halt_min_version` resume.

**From a snapshot.** <https://snapshots.gno.land/> publishes a pruned database (`db/`) of a mainnet node every 30 minutes, each kept 24 hours with its sha256; it holds no key and no configuration. Unpack the latest one into your node directory (`gnoland-data` by default) before its first start, or stop the node and move its `db/` aside first; the page gives the commands. Then start the node on the version [1. Binaries](#1-binaries) names: it syncs from its peers only the blocks since the snapshot, with no stop at past upgrades.

**With gnovisor.** [gnovisor](https://github.com/AviaOne/gnovisor), an open-source upgrade supervisor by AviaOne (the gno.land counterpart of Cosmovisor), runs your node and takes it across every halt, switching the binary when the halt requires it: the past upgrades while the node catches up, from genesis or from a snapshot, then each new halt that GovDAO votes, once the node is at the tip. It prepares each version's binary and `GNOROOT` before the halt. Use gnovisor `v1.3.0` or later: earlier versions loop on the old binary when a node reaches a halt while catching up. gnovisor runs on Linux and starts the node from a binary or from gnoland's container image. Either way it runs the binary of each version's image, built without CGO, so the node must use the default `pebbledb` database, not `lmdbdb` or `mdbxdb`. Its README covers the setup.

**Later halts, by hand.** At a halt GovDAO votes, a node at the tip stops producing blocks but its process keeps running ([what a halt looks like](../../../gno.land/cmd/gnoland/UPGRADES.md#what-a-halt-actually-looks-like)): stop it, and once it has exited, start it again on the version the halt names as its `halt_min_version`.

## 5. Register as a validator candidate

Get your node's consensus public key:

```shell
gnoland secrets get validator_key   # note the validator public key (gpub1...)
```

The registration transaction costs a gas fee, so your operator account needs GNOT. There is **no faucet on mainnet**. Transfers were **locked at launch** per Constitution §126, and GovDAO has since unlocked them (`bank:p:restricted_denoms` is empty), so any address with unlocked GNOT can fund your operator address (a vesting balance moves only as it unlocks).

**Founding validators are funded at genesis**: both your signing address and your operator address hold 1,000 GNOT from the §122 Validator Services Treasury, which covers registration and ordinary management txs. Gas fees are payable from a locked balance — fee collection bypasses both the transfer restriction and the vesting schedule — so the §132 schedule on those rows does not get in your way.

If you join *after* genesis, your operator address will not be in the allocation: fund it with a transfer from any address that holds unlocked GNOT.

Register your profile on the valoper realm, **signed by your operator key** (the `gnokey` account whose `g1...` address you pass as the operator address — the realm rejects the call if the signer doesn't control that address):

```shell
gnokey maketx call \
  --pkgpath gno.land/r/gnops/valopers \
  --func Register \
  --args "<moniker>" \
  --args "<description>" \
  --args "<cloud|on-prem|data-center>" \
  --args "<your operator g1... address>" \
  --args "<your gpub1... consensus pubkey>" \
  --gas-fee 1000000ugnot --gas-wanted 50000000 \
  --chainid gnoland-1 \
  --remote https://rpc.gno.land \
  --broadcast \
  <your-key-name>
```

Registering only lists you as a **candidate**. A GovDAO member must then create and pass a proposal to add you to the active validator set (via `r/sys/validators/v0`). Once that proposal executes, your node joins the valset.

You can review registered valopers and the current set at <https://gno.land/r/gnops/valopers> and <https://gno.land/r/sys/validators/v0>.

## 6. Coordinated upgrades

A coordinated upgrade starts with a GovDAO proposal that sets a halt height and a minimum version (`halt_min_version`); follow the proposals at <https://gno.land/r/gov/dao>. [`UPGRADES.md`](./UPGRADES.md) lists the release only after the halt. Before the halt height:

- install the new version next to the one you run, checked against its `CHECKSUMS.txt` and with a `GNOROOT` checkout of the same tag;
- check that `gnoland config get halt_height` prints `0`. The node reads this value only when it starts, and logs `Halt height configured` at info level when it is set, so also check that this line is absent from its log since the last start. A future height, in the file or in the running node, makes your node halt out of step with the network: set it to `0` and restart the node before that height.

At the halt height your node logs `GovDAO halt height reached, will halt after this block`, commits that block and stops producing blocks. On a node at the tip the process does not exit: the RPC stays up and the node idles, so a supervisor that restarts on exit (systemd `Restart=on-failure`, a container restart policy) does not fire. Stop the process yourself and wait until it has exited, so two instances never sign at once, then start the new version, which must satisfy `halt_min_version`, on the same data directory, unless the upgrade comes with a new `genesis.json` for a genesis replay. A node still catching up when it reaches the halt exits instead (code 2); start it on the new version too. The chain resumes once validators holding more than two thirds of the voting power run the new version. Details: [what a halt actually looks like](../../../gno.land/cmd/gnoland/UPGRADES.md#what-a-halt-actually-looks-like).
