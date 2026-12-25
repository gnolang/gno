> **v0 — unaudited.** This realm has not been formally audited.
> Use it in production at your own risk.

# Multisig treasury

`gno.land/r/nt/multisig/v0` is a factory. Anyone can create an M-of-N
safe. Each safe has its own address, derived with `cur.Sub`, and only
its signers can move what that address holds.

The rules live in [`gno.land/p/nt/multisig/v0`](../../../../p/nt/multisig/v0).
The design notes are in
[`gno.land/adr/pr6541_multisig_treasury.md`](../../../../../../gno.land/adr/pr6541_multisig_treasury.md).

This is not the tm2 multisig that holds the genesis treasuries. Those
are accounts. This is a realm: it can queue a payment, hold GRC20, and
show its state. It does not move the GovDAO or NT balances by being
deployed.

## What a proposal can do

- Send native coins (`ProposeCoin`).
- Send a GRC20 registered in `gno.land/r/nt/grc20reg/v0` (`ProposeGRC20`).
- Authorize another realm to pull a payload once (`ProposeCall`, then
  that realm's `Consume`). The safe does not call the target. There is
  no dynamic cross-realm call in the VM today.
- Add or remove a signer, change the threshold, change the timelock,
  pause, or unpause.

Pause blocks coins, GRC20, and call authorizations. Signer changes and
unpause still run. Removing a signer drops that signer's outstanding
approvals and rejections. Only the proposer can cancel an unarmed
proposal. Any other signer rejects it instead. A proposal is cancelled
once `len(signers) - threshold + 1` current signers have rejected,
which is the smallest set that can no longer reach the threshold. One
signer is never enough to cancel someone else's proposal, including a
proposal to remove that signer. Revoking under the threshold restarts
the timelock.

Once a proposal is armed, signers who did not approve cannot stop it.
The timelock is time to notice. An approver can revoke, which disarms
the proposal and starts the timelock over if it is approved again.
Raising the safe's delay holds spends that are already pending:
execution waits for the longer of the delay stored on the proposal and
the safe's delay at execution. Lowering the delay does not make a
pending proposal executable any sooner. If that longer delay runs past
`expiresAt`, the proposal expires.

Signers are authenticated by `cur.Previous().Address()`. An EOA can
call via `maketx call` or `maketx run` (batching e.g. propose +
approve in one transaction); a published realm can be a signer if its
own package address is on the list, while a relaying realm cannot act
on `OriginCaller`'s behalf. `Deposit` inspects `OriginSend`, so it
requires a direct `maketx call` (`cur.Previous().IsUserCall()`).

Limits: 32 signers, 64 pending proposals, at most 32 of those from one
signer, 128 retained proposals (older finished ones are dropped). An
executed call authorization stays until 14 days after execution and
can then be dropped. 1024 safes on this factory, and at most 64 from
one creator. Delay up to 30 days. Expiry at most 366 days out and
always later than `now + delay`. A native denom has to match the
chain's denom grammar. Signers and payees are stored in the lowercase
bech32 form the chain uses for the caller, so an uppercase copy of an
address is the same signer, not a second slot.

## Local node

From `examples/`:

```sh
gnodev
```

The dev node serves RPC at `127.0.0.1:26657` (chain id `dev`) and the
web UI at `http://127.0.0.1:8888/r/nt/multisig/v0`. `devtest` is
pre-funded. `gnokey list` prints its address. Add more keys for a real
threshold:

```sh
gnokey add alice
gnokey add bob
```

Fund them from `devtest` with `gnokey maketx send` if you want more
than one signer. A 1-of-1 safe owned by `devtest` is enough to see the
flow.

## Create a safe

Signers are a comma-separated list. `threshold` is how many must
approve. `delay` is the timelock in seconds; `0` executes as soon as
the threshold is met.

```sh
gnokey maketx call \
  -pkgpath "gno.land/r/nt/multisig/v0" \
  -func "Create" \
  -args "ops" \
  -args "g1...alice,g1...bob,g1...carol" \
  -args 2 \
  -args 3600 \
  -gas-fee 1000000ugnot -gas-wanted 5000000 \
  -broadcast -chainid dev -remote 127.0.0.1:26657 \
  devtest
```

The call returns the safe id. Its address:

```sh
gnokey query vm/qeval \
  -data 'gno.land/r/nt/multisig/v0.SafeAddress(1)' \
  -remote 127.0.0.1:26657
```

## Put coins in

Send to the safe address, not to the factory. Non-payable calls such
as `Create` reject `-send` at the VM layer.

```sh
gnokey maketx send \
  -to "<safe address>" \
  -send "1000000ugnot" \
  -gas-fee 2000ugnot -gas-wanted 200000 \
  -broadcast -chainid dev -remote 127.0.0.1:26657 \
  devtest
```

`Deposit` is the alternative when coins are attached to a call. It
only accepts a direct user call (`IsUserCall`) and forwards the entire
`-send` envelope to the safe so nothing can be left stranded on the
factory:

```sh
gnokey maketx call \
  -pkgpath "gno.land/r/nt/multisig/v0" \
  -func "Deposit" \
  -args 1 \
  -send "1000000ugnot" \
  -gas-fee 1000000ugnot -gas-wanted 3000000 \
  -broadcast -chainid dev -remote 127.0.0.1:26657 \
  devtest
```

GRC20 is an ordinary transfer to the same address, then `WatchToken`
with the registry key (`realmPath.SYMBOL`) so the page shows the
balance.

## Propose, approve, execute

`expiresAt` is a unix timestamp, later than now plus the timelock.

```sh
gnokey maketx call \
  -pkgpath "gno.land/r/nt/multisig/v0" \
  -func "ProposeCoin" \
  -args 1 \
  -args "g1...dest" \
  -args "ugnot" \
  -args 500000 \
  -args 1800000000 \
  -args "payroll" \
  -gas-fee 1000000ugnot -gas-wanted 5000000 \
  -broadcast -chainid dev -remote 127.0.0.1:26657 \
  alice
```

The call returns the proposal id. Each signer:

```sh
gnokey maketx call \
  -pkgpath "gno.land/r/nt/multisig/v0" \
  -func "Approve" \
  -args 1 -args 1 \
  -gas-fee 1000000ugnot -gas-wanted 3000000 \
  -broadcast -chainid dev -remote 127.0.0.1:26657 \
  alice
```

After the threshold and the timelock:

```sh
gnokey maketx call \
  -pkgpath "gno.land/r/nt/multisig/v0" \
  -func "Execute" \
  -args 1 -args 1 \
  -gas-fee 1000000ugnot -gas-wanted 5000000 \
  -broadcast -chainid dev -remote 127.0.0.1:26657 \
  bob
```

`Revoke` and `Cancel` take the same two ids. A second `Execute` fails.
`ProposalStatus` and `Balance` are reads:

```sh
gnokey query vm/qeval \
  -data 'gno.land/r/nt/multisig/v0.ProposalStatus(1, 1)' \
  -remote 127.0.0.1:26657
```

## Call authorization

`ProposeCall` records `targetPkg` and a payload. `Execute` does not
enter that realm. The target, in its own transaction, calls `Consume`
with the safe id, the proposal id, the safe address it trusts, and the
minimum threshold it accepts:

```sh
gnokey maketx call \
  -pkgpath "gno.land/r/nt/multisig/v0" \
  -func "Consume" \
  -args 1 -args 1 \
  -args "<trusted safe address>" \
  -args 2 \
  ...
```

**Hard-code that address and threshold in the target.** `Consume`
rejects the call unless the safe's address is the one passed in and
its threshold is at least that minimum. A 1-of-1 safe an attacker
created does not satisfy a target that names the treasury. `Consume`
also checks that the caller realm's path is `targetPkg`, returns the
payload once, and refuses a pull after 14 days. The safe never runs
the target's code.

## Pages

- `/r/nt/multisig/v0` lists safes.
- `/r/nt/multisig/v0:<id>` shows signers, balances, and proposals.
- `/r/nt/multisig/v0:<id>/<proposal>` shows one proposal and help links.

Only `ugnot`, denoms added with `WatchDenom`, and tokens added with
`WatchToken` are shown. Listing every denom would let a stranger set
the gas cost by sending a new one.
