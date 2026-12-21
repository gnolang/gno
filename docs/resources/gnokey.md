# `gnokey` command reference

`gnokey` is the official command-line client for Gno.land. This reference lists
every `gnokey` command and covers deploying packages, calling and scripting
realms, and reading chain state.

`gnokey` is a production tool and stays deliberately minimal: signing keys and
talking to a live network, nothing more. Developer conveniences, for example a
transaction template system or realm scaffolding, would belong in a development
tool that could come in the future, the same way
[`gnodev`](./gnodev.md) exists so you can develop locally without
driving a full node through the `gnoland` toolchain.

For everyday wallet use, see
[Using the `gnokey` wallet](../users/using-gnokey.md). For a guided first deploy,
follow [Getting started](../builders/getting-started.md). If you don't have
`gnokey` yet, see [Installation](../builders/install.md).

## Commands

| Command | What it does |
|---------|-------------|
| [`add`](../users/using-gnokey.md#managing-key-pairs) | create or import a key pair |
| [`add bech32`](../../gno.land/cmd/gnokey/README.md#multisig-k-of-n) | add a watch-only key from a bech32 public key |
| [`add multisig`](../../gno.land/cmd/gnokey/README.md#multisig-k-of-n) | create a multisig key from member keys |
| `add ledger` | add a key from a Ledger device |
| [`list`](../users/using-gnokey.md#managing-key-pairs) | list keys in a keybase |
| `delete` | delete a key |
| [`export`](../../gno.land/cmd/gnokey/README.md#exporting-and-importing-keys) | export a private key as encrypted armor |
| [`import`](../../gno.land/cmd/gnokey/README.md#exporting-and-importing-keys) | import an encrypted private key |
| `generate` | generate a BIP39 mnemonic |
| `rotate` | change a key's keybase password |
| [`maketx`](#making-transactions) | build, sign, and broadcast transactions |
| [`maketx enablepkg`](#enablepkg-and-rejectpkg) | activate a package awaiting approval |
| [`maketx rejectpkg`](#enablepkg-and-rejectpkg) | remove a package awaiting approval |
| [`maketx session`](../../gno.land/cmd/gnokey/README.md#session) | create, revoke, or revokeall session accounts |
| [`query`](#querying-a-gnoland-network) | read chain state without spending gas |
| [`sign`](../../gno.land/cmd/gnokey/README.md#airgapped-signing) | sign an unsigned transaction |
| [`broadcast`](../../gno.land/cmd/gnokey/README.md#airgapped-signing) | broadcast a signed transaction |
| [`verify`](../../gno.land/cmd/gnokey/README.md#verifying-a-signature) | verify a transaction signature |
| [`multisign`](../../gno.land/cmd/gnokey/README.md#multisig-k-of-n) | combine multisig signatures |
| [`sign-data`](../users/using-gnokey.md#proving-you-control-an-address) | sign a text to prove control of an address, off-chain |
| [`verify-data`](../users/using-gnokey.md#proving-you-control-an-address) | verify a `sign-data` proof |
| `version` | print the `gnokey` binary version |

## Making transactions

Four message types deploy and call code and move coins:

| Message      | What it does                            |
|--------------|-----------------------------------------|
| `AddPackage` | upload new code to the chain            |
| `Call`       | call an exported realm function         |
| `Send`       | transfer coins between addresses        |
| `Run`        | execute a Gno script against the chain  |

Each `maketx` command sends a transaction holding exactly one message, signed
with a key from your keybase (see
[Using the `gnokey` wallet](../users/using-gnokey.md#managing-key-pairs)). A
transaction carrying several messages has to be built in Go, with the
[`gnoclient`](https://gnolang.github.io/gno/github.com/gnolang/gno/gno.land/pkg/gnoclient.html)
package. Every command takes the same base flags, and
`gnokey maketx <command> -h` lists each with its default. What the help leaves
out:

- `-gas-wanted` and `-gas-fee`: see [Gas fees](./gas-fees.md).
- `-chainid` defaults to `dev` and `-remote` to `127.0.0.1:26657`, a local node.
  For any other network, set both to the matching pair from
  [Network configuration](./gnoland-networks.md).
- `-broadcast=false` prints the unsigned transaction instead of sending it, the
  first step of [airgapped signing](../../gno.land/cmd/gnokey/README.md#airgapped-signing).
- `-master` names the master account when a
  [session](../../gno.land/cmd/gnokey/README.md#session) key signs.

Every successful transaction prints the same summary. The line above `OK!`
holds a `Call`'s return value, and is empty for a send:

```console

OK!
GAS WANTED: 2000000
GAS USED:   1237486
HEIGHT:     3
EVENTS:     [{"from":"g1jg8mtutu9khhfwc4nxmuhcpftf0pajdhfvsqf5","to":"g1khhdctawhehafxzm2gctz4fe9hf7gqdd8gwl3l","coins":[{"denom":"ugnot","amount":100000}]}]
INFO:
TX HASH:    HFobWN0hrLQzHeNyYgPMigfwgiQ0dtlgOTlltmMl/hg=
```

Transactions that change [storage deposits](./storage-deposit.md) add
`STORAGE DELTA`, `STORAGE FEE` (or `STORAGE REFUND`), and `TOTAL TX COST`
lines, and `addpkg` appends a `PKGPATH` line.

For an end-to-end deploy-and-call walkthrough, see
[Getting started](../builders/getting-started.md).

### `AddPackage`

`AddPackage` uploads new code to the chain with `gnokey maketx addpkg`, from the
local directory `-pkgdir` to the on-chain path `-pkgpath`. `-max-deposit` caps
the GNOT locked for [storage deposit](./storage-deposit.md). `-send` is refused
for a `/p/` package, and on a chain running the `inert` code submission policy
described under [`enablepkg` and `rejectpkg`](#enablepkg-and-rejectpkg).

Run it from the package directory, publishing to a path under a
[namespace](./users-and-teams.md) you own. This deploys to the testnet: put its
current chain ID, listed in [Networks](./gnoland-networks.md), in place of
`<chain-id>`:

```bash
gnokey maketx addpkg \
  -pkgpath "gno.land/p/examplenamespace/hello_world" \
  -pkgdir "." \
  -gas-fee 4000ugnot \
  -gas-wanted 4000000 \
  -chainid <chain-id> \
  -remote "https://rpc.latest.testnets.gno.land:443" \
  mykey
```

The testnet enables a new package a few seconds after `addpkg`. To see where it
stands:

```bash
gnokey query vm/qpkgmeta_json \
  -data "gno.land/p/examplenamespace/hello_world" \
  -remote "https://rpc.latest.testnets.gno.land:443"
```

It reads `"status":"live"` once the package is enabled, `"inert"` until then,
and `"absent"` if nothing landed at that path. A package the approver refused
still reads "waiting for a package approver to enable it", so if it is still
inert after a minute, ask on [Discord](https://discord.com/invite/gnoland).

`-pkgpath` decides where the code lives on chain; on deploy it overwrites the
`module` declared in the package's `gnomod.toml`, so keep the two in sync. For
writing the package and declaring that path, see
[Getting started](../builders/getting-started.md) and
[Configuring Gno projects](./configuring-gno-projects.md#gnomodtoml).

### `Call`

`Call` invokes an exported realm function with `gnokey maketx call`: `-pkgpath`
names the realm, `-func` the function, and each `-args` one argument, in order.
`-send` attaches coins to the call, and `-max-deposit` caps the storage deposit.
A non-zero `-send` fails the call with `UnobservedSendError` when the function
never reads the coins it was sent.

`-func` must name an exported crossing function, one declared with a leading
`cur realm` parameter. Non-crossing functions are rejected; read them with
[`vm/qeval`](#vmqeval), or call them from [`Run`](#run).

This calls `Deposit` on the [`wugnot` realm](https://gno.land/r/gnoland/wugnot),
which turns the `1000ugnot` sent with `-send` into 1000 `wugnot` tokens:

```bash
gnokey maketx call \
  -pkgpath gno.land/r/gnoland/wugnot \
  -func Deposit \
  -send 1000ugnot \
  -gas-fee 15000ugnot -gas-wanted 15000000 \
  -chainid gnoland-1 -remote https://rpc.gno.land:443 \
  mykey
```

:::info `Call` always uses gas

`maketx call` spends gas even when the function only reads state. To read without
paying, use the [`vm/qeval`](#vmqeval) query instead.

:::

#### Variadic functions

Pass one `-args` flag per variadic element. Given:

```go
func Add(cur realm, nums ...int) int
```

call it with any number of arguments:

```bash
# Two variadic args (base flags omitted)
gnokey maketx call -pkgpath gno.land/r/tests/vm/variadic -func Add -args 10 -args 20 ...

# Zero variadic args (omit -args entirely)
gnokey maketx call -pkgpath gno.land/r/tests/vm/variadic -func Add ...
```

Slice expansion (passing `nums...`) is not supported; pass each element as its
own `-args`.

### `Send`

`Send` transfers coins between two addresses with `gnokey maketx send`: `-to`
names the recipient and `-send` the amount, as `<amount><denom>`:

```bash
gnokey maketx send \
  -to <recipient-g1-address> \
  -send 1000000ugnot \
  -gas-fee 2000ugnot -gas-wanted 2000000 \
  -chainid gnoland-1 -remote https://rpc.gno.land:443 \
  mykey
```

### `Run`

`gnokey maketx run` sends a short Gno program instead of a single function call.
The program is a `main` package with a `main` function. It can call any exported
function of any realm, and any method of an object a realm exports, which `Call`
cannot reach. What it prints with `println` comes back in the output. The whole
program is one transaction: if it panics, none of its changes are kept. For what
only `Run` can do, see [When to use `Run` over `Call`](#when-to-use-run-over-call).

This program increments the [counter realm](../../examples/gno.land/r/demo/counter)
and prints the new value. `Run` is not open to everyone on the public testnet,
and the counter realm is not deployed there, so it runs against a local
[gnodev](./gnodev.md) chain, which serves the example realms:

```go
package main

import "gno.land/r/demo/counter"

func main(cur realm) {
	println(counter.Increment(cross(cur)))
}
```

Save it as `script.gno` and send it:

```bash
gnokey maketx run \
  -gas-fee 20000ugnot \
  -gas-wanted 20000000 \
  -chainid dev \
  -remote "http://localhost:26657" \
  mykey ./script.gno
```

The printed value comes first, above the usual summary:

```console
1
OK!
```

`-max-deposit` works as for `Call`. `-send` does not pay a realm here: under
`Run` the coins go from your address back to it. To pay a realm, use
`maketx call -send`.

A run can send coins from your account to another address only up to
`-max-send`, summed over the whole run, whichever code makes the transfer.
Without the flag such a send fails with
`run sends more coins than its max send allows`.

The [storage deposit](./storage-deposit.md) is not a send, yet a script you
have not read can move it away too. A realm the script calls can store data
paid from your deposit, and whoever frees that data later gets the deposit
back while `ugnot` transfers are unrestricted. `-max-deposit` caps it, and
without the flag the cap is the chain's `vm:p:default_deposit` parameter,
100,000,000ugnot by default. Set both flags to what the script needs:

```bash
gnokey maketx run \
  -max-send 1000ugnot \
  -max-deposit 1000000ugnot \
  -gas-fee 20000ugnot \
  -gas-wanted 20000000 \
  -chainid dev \
  -remote "http://localhost:26657" \
  mykey ./script.gno
```

#### When to use `Run` over `Call`

**1. Calling a method on an object.** `Call` only reaches a realm's exported
functions. `Run` can also use the objects a realm exports. If a realm exposes
`var Pool *Token`, and `Token` has a `Balance()` method:

```go
package main

import "gno.land/r/myrealm"

func main() {
	println(myrealm.Pool.Balance())
}
```

The same goes for a function `Call` refuses because it takes no `cur realm`:
`Run` calls it like any other.

**2. Several calls in one transaction.** `Call` sends one call per transaction.
`Run` can loop or chain calls, and they all succeed or fail together. This
increments the counter five times and prints each new value:

```go
package main

import "gno.land/r/demo/counter"

func main(cur realm) {
	for i := 0; i < 5; i++ {
		println(counter.Increment(cross(cur)))
	}
}
```

**3. Passing a slice or a map.** `-args` carries only booleans, numbers, strings
and base64-encoded `[]byte` or `[N]byte`. `Run` can build a slice or a map and
pass it on:

```go
package main

import "gno.land/r/myrealm"

func main(cur realm) {
	tags := []string{"gno", "blockchain"}
	myrealm.CreatePost(cross(cur), "Hello", tags)
}
```

#### Limits of `Run`

A struct type the target realm declares can only be built inside that realm, so
a program building `myrealm.Post` panics with
`cannot allocate gno.land/r/myrealm.Post in realm gno.land/e/<address>/run`. A
realm that wants a struct takes its fields, as `CreatePost` does above, and
builds it itself. A struct whose type comes from a `/p/` package, or has no
declared name, can be built in the program.

A chain can limit `Run` to the addresses in its `vm:p:run_submitters`
parameter, and an empty list lets anyone send it. Read it with
`gnokey query params/vm:p:run_submitters -remote <rpc>`.

### `enablepkg` and `rejectpkg`

On a chain whose `code_submission_policy` parameter is `inert`, which
`gnokey query params/vm:p:code_submission_policy -remote <rpc>` prints, `addpkg`
parks the package rather than deploying it: the code is stored, but nothing
type-checks it, runs it, or can import it until an address listed in the
`pkg_approvers` parameter activates it. List what is waiting with
[`vm/qinertpaths`](#vmqinertpaths).

`gnokey maketx enablepkg -pkgpath <path>` activates a parked package, and only
an approver can send it. It takes exactly one of `-pkgdir`, a local copy of the
source you reviewed, which it hashes, and `-pkg-hash`, a hash computed
elsewhere. `-pkg-height`, the block the reviewed submission landed in, makes any
re-submission invalidate the approval:

```bash
gnokey maketx enablepkg \
  -pkgpath gno.land/r/<namespace>/<pkg> \
  -pkgdir ./reviewed-copy \
  -gas-fee 10000ugnot -gas-wanted 10000000 \
  -chainid gnoland-1 -remote https://rpc.gno.land:443 \
  approverkey
```

Activating type-checks and runs the package, so a large one needs more gas than
this; size it with `-simulate only`.

Hash your own reviewed copy, never one read from the chain: the submitter can
replace the parked bytes at any time, and a hash taken from the chain approves
whatever is parked at that moment.

`gnokey maketx rejectpkg` removes a parked package. An approver, the address
that submitted it, or the owner of a live package at the same path can send it,
and the submission charge is not refunded:

```bash
gnokey maketx rejectpkg \
  -pkgpath gno.land/r/<namespace>/<pkg> \
  -gas-fee 2000ugnot -gas-wanted 2000000 \
  -chainid gnoland-1 -remote https://rpc.gno.land:443 \
  mykey
```

## Operator workflows

These live in the [`gnokey` README](../../gno.land/cmd/gnokey/README.md):

- [Airgapped signing](../../gno.land/cmd/gnokey/README.md#airgapped-signing): sign on an offline machine
- [Multisig](../../gno.land/cmd/gnokey/README.md#multisig-k-of-n): an account that spends only when k of its n
  members sign
- [Session accounts](../../gno.land/cmd/gnokey/README.md#session): let a second key sign chosen messages for you
- [Exporting and importing keys](../../gno.land/cmd/gnokey/README.md#exporting-and-importing-keys): move a key
  between keybases

## Querying a Gno.land network

`gnokey query` sends ABCI queries, which read network state without spending gas.
`-remote` names the node to read from, `127.0.0.1:26657` by default; `-data`
carries the query argument, and `-height` reads the state at a specific block
instead of the latest one. The available queries:

- `auth/accounts/{ADDRESS}` - account information
- `auth/accounts/{ADDRESS}/sessions` - the [session](../../gno.land/cmd/gnokey/README.md#session) accounts of an address
- `auth/gasprice` - the current minimum gas price for transactions
- `bank/balances/{ADDRESS}` - account balances
- `bank/supply/{DENOM}` - the total supply of a denomination
- `params/{MODULE}:{SUBMODULE}:{NAME}` - a module parameter, e.g.
  `params/vm:gno.land/r/myrealm:foo`
- `vm/qfuncs` - the exported functions of a realm
- `vm/qfile` - the file list or file contents of a package path
- `vm/qdoc` - the documentation of a package path, as JSON
- `vm/qeval` - evaluate an expression in read-only mode
- `vm/qrender` - call a realm's `Render` function and return its output
- `vm/qpaths` - list existing package paths
- `vm/qinertpaths` - list package paths parked awaiting approval
- `vm/qpkgmeta_json` - whether one package path is live, inert or absent
- `vm/qstorage` - a realm's storage usage and locked deposit
- `vm/qlatestversion` - the latest deployed version and gap info for a versioned package

For the machine-readable variants (`vm/qeval_json`, `vm/qobject_json`, and
friends), see [Query state API](../builders/query-state-api.md).

### `auth/accounts`

Returns information about an address:

```bash
gnokey query auth/accounts/g1jg8mtutu9khhfwc4nxmuhcpftf0pajdhfvsqf5 -remote http://localhost:26657
```

```console
height: 0
data: {
  "BaseAccount": {
    "address": "g1jg8mtutu9khhfwc4nxmuhcpftf0pajdhfvsqf5",
    "coins": "227984898927ugnot",
    "public_key": {
      "@type": "/tm.PubKeySecp256k1",
      "value": "A+FhNtsXHjLfSJk1lB8FbiL4mGPjc50Kt81J7EKDnJ2y"
    },
    "account_number": "0",
    "sequence": "12"
  },
  "attributes": "0"
}
```

`height` is always `0`, since module queries leave it unset. The state
itself is read at the latest block, or at `-height` if given.

In `data`, the `BaseAccount` object is the TM2 struct for account data, and
gno.land adds an `attributes` field next to it:

- `address` - the account's address
- `coins` - the gas-denom coins the account owns, not the full balance:
  every other denom lives in its own keys and shows up only under
  [`bank/balances`](#bankbalances)
- `public_key` - the TM2 public key the address derives from
- `account_number` - a unique identifier for the account on chain
- `sequence` - a nonce, used to protect against replay attacks
- `attributes` - gno.land status flags as a bitset, such as frozen, validator
  account, or token-lock whitelisted; `"0"` for a plain account

### `bank/balances`

Returns the [coin](./gno-stdlibs.md#coin) balances of an address:

```bash
gnokey query bank/balances/g15vj5q08amlvyd0nx6zjgcvwq2d0gt9fcchrvum -remote https://rpc.gno.land:443
```

```console
height: 0
data: "5147968835830ugnot"
```

### `bank/supply`

Returns how much of a denomination exists across all accounts. A denomination
nobody holds reads `0`, and so does an unknown one:

```bash
gnokey query bank/supply/ugnot -remote https://rpc.gno.land:443
```

```console
height: 0
data: "1333000221686563"
```

The amount comes back quoted, which is how `int64` renders on the wire.

A realm-issued denomination is `/{PKGPATH}:{NAME}` and carries its own slashes,
so it goes straight into the path:

```bash
gnokey query bank/supply//gno.land/r/demo/foo:gold -remote https://rpc.gno.land:443
```

### `auth/gasprice`

Returns the minimum gas price the network requires for transactions, handy for
setting `-gas-fee`:

```bash
gnokey query auth/gasprice -remote https://rpc.gno.land:443
```

```console
height: 0
data: {
  "gas": "1000",
  "price": "1ugnot"
}
```

`data` holds a `GasPrice`: `gas` units cost `price`. How the network moves it is
in [Gas price](./gas-fees.md#gas-price).

### `vm/qfuncs`

Returns the exported functions of a realm path, given with `-data`; package
(`/p/`) paths are rejected. Crossing functions list their leading `cur realm`
parameter:

```bash
gnokey query vm/qfuncs --data "gno.land/r/gnoland/wugnot" -remote https://rpc.gno.land:443
```

The JSON comes back on one line; here it is indented, with the `realm` type of
`cur` cut short:

```
height: 0
data: [
  {
    "FuncName": "Deposit",
    "Params": [{ "Name": "cur", "Type": "interface {...}", "Value": "" }],
    "Results": null
  },
  {
    "FuncName": "Withdraw",
    "Params": [
      { "Name": "cur", "Type": "interface {...}", "Value": "" },
      { "Name": "amount", "Type": "int64", "Value": "" }
    ],
    "Results": null
  },
  // other functions
]
```

### `vm/qfile`

Returns the contents of a package path, given with `-data`. With only the package
path, it lists the files:

```bash
gnokey query vm/qfile -data "gno.land/r/gnoland/wugnot" -remote https://rpc.gno.land:443
```

```console
height: 0
data: gnomod.toml
wugnot.gno
z0_filetest.gno
```

With a file name appended to the path, it returns that file's source:

```bash
gnokey query vm/qfile -data "gno.land/r/gnoland/wugnot/wugnot.gno" -remote https://rpc.gno.land:443
```

```console
height: 0
data: package wugnot

import (
        "chain"
        "chain/banker"
        "chain/runtime"
        "chain/runtime/unsafe"
        "strings"

        "gno.land/p/nt/grc20/v0"
        "gno.land/p/nt/ufmt/v0"
        "gno.land/r/nt/grc20reg/v0"
)
...
```

### `vm/qdoc`

Returns the documentation of a package path, given with `-data`, as JSON. It covers
the package itself and its functions, types, and values:

```bash
gnokey query vm/qdoc --data "gno.land/r/gnops/valopers" -remote https://rpc.gno.land:443
```

The JSON comes back on one line; here it is indented, and `...` marks what is
cut:

```
height: 0
data: {
  "package_path": "gno.land/r/gnops/valopers",
  "package_line": "package valopers // import \"gno.land/r/gnops/valopers\"",
  "package_doc": "Package valopers is designed around the permissionless lifecycle of valoper profiles.\n",
  "imports": ["chain", "chain/runtime", ...],
  "bugs": null,
  "values": [...],
  "funcs": [
    {
      "type": "",
      "name": "GetByAddr",
      "crossing": false,
      "signature": "func GetByAddr(addr address) Valoper",
      "doc": "GetByAddr fetches the valoper using the operator address, if present.\n",
      "params": [{ "name": "addr", "type": "address", "doc": "" }],
      "results": [{ "name": "", "type": "Valoper", "doc": "" }],
      "file": "valopers.gno",
      "line": "422"
    },
    ...
  ],
  "types": [
    {
      "name": "Valoper",
      "type": "struct { ... }",
      "doc": "Valoper represents a validator operator profile.\n",
      "alias": false,
      "kind": "struct",
      "fields": [{ "name": "Moniker", "type": "string", "doc": "// A human-readable name\n" }, ...],
      "file": "valopers.gno",
      "line": "74"
    },
    ...
  ]
}
```

### `vm/qeval`

Evaluates a Gno expression, typically a call to an exported function, in
read-only mode without paying gas:

```bash
gnokey query vm/qeval -remote http://localhost:26657 -data "gno.land/r/gnoland/wugnot.BalanceOf(\"g1jg8mtutu9khhfwc4nxmuhcpftf0pajdhfvsqf5\")"
```

This returns the `wugnot` balance of the address without a transaction.
Quotation marks around string arguments must be escaped. Queries still run under
an internal gas cap, so unbounded evaluations can fail.

### `vm/qrender`

Evaluates `Render(<renderpath>)` on a package path, given as
`<pkgpath>:<renderpath>`. The colon is required; with nothing after it, the
realm renders its root path:

```bash
gnokey query vm/qrender --data "gno.land/r/gnoland/wugnot:" -remote https://rpc.gno.land:443
```

```console
height: 0
data: # wrapped GNOT ($wugnot)

* **Decimals**: 0
* **Total supply**: 5012404
* **Known accounts**: 2
```

:::info Specifying a path to `Render()`

To render a specific path, use the `<pkgpath>:<renderpath>` syntax. For example,
the `wugnot` realm renders the balance of an address at:

```bash
gnokey query vm/qrender --data "gno.land/r/gnoland/wugnot:balance/g125em6arxsnj49vx35f0n0z34putv5ty3376fg5" -remote https://rpc.gno.land:443
```

The realm decides what paths it accepts; look at its `Render()` function to see
which ones it handles.

:::

### `vm/qpaths`

Lists existing package paths that start with the prefix given via `-data`. With
no prefix, it lists every known path, including those from `stdlibs`:

```bash
gnokey query vm/qpaths --data "gno.land/r/gnoland" -remote https://rpc.gno.land:443
```

```console
height: 0
data: gno.land/r/gnoland/blog
gno.land/r/gnoland/boards2/v0
gno.land/r/gnoland/coins
gno.land/r/gnoland/wugnot
```

A prefix can also be a `@username`, which lists that user's `/p` and `/r`
sub-packages:

```bash
gnokey query vm/qpaths --data "@foo" -remote https://rpc.gno.land:443
```

Append `?limit=<x>` to cap the number of results (default `1000`; values above
`10000` are capped to `10000`). Quote the whole query string so the shell keeps
it in one piece:

```bash
gnokey query "vm/qpaths?limit=3" --data "gno.land/r/gnoland" -remote https://rpc.gno.land:443
```

### `vm/qinertpaths`

Lists the paths of packages parked awaiting approval (see
[`enablepkg` and `rejectpkg`](#enablepkg-and-rejectpkg)) that start with the
prefix given via `-data`. `vm/qpaths` never lists them, since a parked package
is not live. It takes the same `?limit=<x>` suffix:

```bash
gnokey query "vm/qinertpaths?limit=3" -remote https://rpc.gno.land:443
```

```console
height: 0
data: gno.land/r/g1n4pl5uc4yt5r96m9w6fmdznx3x0jyg8l6arhmt/bazaar/genesis
gno.land/r/g1n4pl5uc4yt5r96m9w6fmdznx3x0jyg8l6arhmt/bazaar/gnft
gno.land/r/g1n4pl5uc4yt5r96m9w6fmdznx3x0jyg8l6arhmt/zdex/v1
```

### `vm/qpkgmeta_json`

Returns the status of the one package path given via `-data`: `live` once it
is enabled, `inert` until then, and `absent` if nothing was deployed there:

```bash
gnokey query vm/qpkgmeta_json -data "gno.land/r/gnoland/wugnot" -remote https://rpc.gno.land:443
```

```console
height: 0
data: {"path":"gno.land/r/gnoland/wugnot","status":"live","creator":"g1edq4dugw0sgat4zxcw9xardvuydqf6cgleuc8p"}
```

### `vm/qstorage`

Returns the current storage usage and deposit of a realm:

```bash
gnokey query vm/qstorage --data "gno.land/r/gnoland/wugnot" -remote https://rpc.gno.land:443
```

```
height: 0
data: storage: 1297109, deposit: 129710900
```

`storage` is the bytes the realm uses and `deposit` the `ugnot` it has locked;
see [Storage deposit](./storage-deposit.md).

### `vm/qlatestversion`

Returns information about the deployed versions of a package, including the
highest version, the missing version count, and the first gap:

```bash
gnokey query vm/qlatestversion --data "gno.land/p/demo/avl" -remote https://rpc.gno.land:443
```

Sample Output (sequential versions v0, v1, v2 deployed):

```json
{"latest": "v2", "missing": 0}
```

Sample Output (v0, v1, v3 deployed — v2 is missing):

```json
{"latest": "v3", "first_missing": "v2", "missing": 1}
```

- `latest` — the highest deployed version (e.g. `"v5"`)
- `first_missing` — the first version gap, if any (omitted when `missing` is 0)
- `missing` — total count of missing versions between v0 and latest

`gnokey maketx addpkg` uses this query to soft-check version gaps when deploying a
`/vN` package. If a predecessor version is missing it prints a warning to stderr,
and if the gap from the latest on-chain version exceeds 5 it blocks the deploy
unless `--force` is passed. The check is best-effort: network errors, unreachable
remotes, and nodes that do not support the query are ignored silently so offline
or older-node usage is unaffected.
