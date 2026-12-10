# uint256 tokens as int64 grc20 unit wrappers, owned by the token's realm

## Problem

An 18-decimal ERC20 overflows int64 at about 9.22 tokens. gno coins and grc20
v0 are int64. The IBC Ethereum bridge (gnolang/gno#6375, allinbits/gno-realms)
answers this with native uint256 (#6387) and a uint256 grc20 v1 (#6388), and
gno-realms ADR 0005 dropped an earlier 6-decimal wrapper on the Ethereum side
(E10) because of dust and the 18-decimal cap.

Making grc20 v1 the token every gno app must handle pushes uint256 into DEXes,
wallets and every realm that only ever needs readable int64 numbers. uint256 is
only needed where the token enters gno: at the bridge, or whatever realm owns
a uint256 balance.

## Design

Keep uint256 at the edge, inside the realm that owns the token, and give the
rest of gno plain int64 grc20 tokens, one per SI unit, at an exact fixed rate.
There is no central registry realm.

```mermaid
flowchart LR
    eth["Ethereum (IBC v2 / ICS20)"] --> bridge
    other["other uint256 sources"] --> app
    subgraph owners["owner realms: uint256 balances"]
        bridge["IBC bridge realm"]
        app["any uint256 app realm"]
    end
    lib["p/nt/units + p/nt/u256ledger"] -. embedded in .-> bridge
    lib -. embedded in .-> app
    bridge -- "creates, registers" --> units["int64 grc20 units: ETH, mETH, uETH"]
    app -- "creates, registers" --> units
    units --> reg["r/nt/grc20reg (key: owner path . symbol)"]
    reg --> swap["gnoswap"]
    reg --> wallets["wallets"]
    reg --> apps["any grc20 app"]
```

- `gno.land/p/nt/u256ledger/v0`: one denom's uint256 balances, minted,
  burned and a locked escrow. Every mutation refuses overflow and underflow.
- `gno.land/p/nt/units/v0`: a `Family` is one denom, held in the state of
  the realm that owns it: its u256ledger plus its unit tokens.

### Units

A unit is a 64-bit window of the uint256 amount: a decimal shift k such that
amounts are int64 multiples of 10^k base units. A denom with D decimals gets
one unit every 3 decimals, from the whole token down to the finest SI step
that is a whole number of base units: ETH, mETH, uETH, nETH, pETH, fETH, aETH;
for BTC (8) BTC, mBTC, uBTC. A unit at exponent e is worth 10^(D-e) base units.

- `Wrap` locks amount x 10^(D-e) and mints; `Unwrap` burns and unlocks.
- `Convert` floors, leaves the remainder in the source unit and returns both.
- `MintWrapped` is the receive path: mint base units and wrap as many whole
  units as fit. It never fails on the unit's int64 cap: if wrapping would
  overflow the unit's supply, everything stays in the uint256 balance and it
  reports `fallback`. It decides before changing any state.
- Anything that would overflow a unit's int64 supply is refused before state
  changes.

No unit above the whole token: METH (mega) and mETH (milli) differ only by
case, and an int64 of whole tokens already counts 9.2e18 of them. Each unit
token counts its own unit with 0 grc20 decimals, so a wallet shows "1500
mETH" and the symbol says what one atom is.

Invariant, checked by `CheckInvariant` and tested over a pseudo-random
sequence: sum over units of supply x 10^(D-e) equals the escrow, and the
escrow plus the free uint256 balances equal minted minus burned.

### Unit tokens and grc20reg

A unit's grc20 token is created on demand, on the first Wrap (or Convert, or
receive) into that unit, or eagerly by an owner that ensures every unit at
once. `Family.Ensure(unit, cur)` creates it with `grc20.NewToken(..., cur)`,
which binds the token to the owner realm, and returns it with a `created`
flag. A p/ package cannot use `cross`, so the Family cannot register for its
caller; the owner registers the token itself, in the same call:

```go
func ensure(cur realm, unit string) {
	tok, created, err := eth.Ensure(unit, cur)
	check(err)
	if created {
		grc20reg.Register(cross(cur), tok, "")
	}
}
```

grc20reg keys a token by the registering realm's path plus its symbol:
`gno.land/r/<bridge>.mETH`. Keys are distinct per owner by construction, so
there is no global symbol race and no tag counter. Inside one owner, two
denoms with the same symbol (two USDC from two channels) would collide;
`NewFamily` takes an optional tag for that case, appended after a dash
(`mUSDC-b`), chosen by the owner.

### Authority

A Family has no authority model. Its mutators act with the owner's full
power, so the owner decides who may act from `cur.Previous()`, and a realm
must never return a `*Family` or store it where another realm can reach it:
anyone holding one can mint. The package doc says so. `Unit` and
`grc20.Token` values it hands out have read methods only, and the grc20
ledgers never leave it. A bridge burns only its own balance: a holder sends
value back first (unwraps and transfers, or approves the bridge on a unit
token so it pulls).

uint256 library: `gno.land/p/gnoswap/uint256/v1`, vendored into `examples/`
at the same path so imports resolve the same in tests and on gnoland-1.

- Why not `p/onbloc/uint256/v0`: the genesis onbloc uint256 and int256
  libraries have known bugs (gnolang/gno-fixes #566, #567, #572: wrapping,
  sign inversion, aliased Div/Mod corrupting results). The GnoSwap
  maintainers advised the gnoswap package as the more stable one.
- Provenance: the nine `.gno` files and `README.md` are byte for byte what
  `vm/qfile` returns for the package on gnoland-1 (deployed at height 77237),
  and identical to `contract/p/gnoswap/uint256/v1` in gnoswap-labs/gnoswap at
  bd08145 (last change to the directory: b4c69bc, 2026-09-16). The deployed
  `gnomod.toml` only adds the chain's `[addpkg]` block; the vendored one is
  the repo's. Tests and `LICENSE` come from the repo.
- License: the directory carries its own BSD 3-Clause `LICENSE` (port of
  holiman/uint256), kept alongside; the rest of the gnoswap repo is AGPL-3.0.
- Audit: OpenZeppelin's "GnoSwap Extended Audit" (Dec 23, 2025) in the
  gnoswap repo cites `p/gnoswap/int256`, `gnsmath`, `store` and
  `version_manager` at commit 10f01f0f, and no uint256 file. Whether uint256
  was in scope is unknown from the report alone.
- Aliasing: `Div`, `Mod` and `Mul` build the result in a local and then
  write the receiver, and `udivrem` copies both operands, so aliased
  receivers are safe. `Add`, `Sub` and `Mul` wrap modulo 2^256: every
  addition that could overflow uses `AddOverflow`, and every `Sub` follows
  an `Lt` check, so no refusal depends on the library.

Paths are under `p/nt`, next to `p/nt/grc20`. The `nt` namespace is
registered at genesis, so deploying them on gnoland-1 needs its key holder or
a GovDAO decision; on a fresh chain they go in genesis.

## Why no registry realm

- Squatting is gone by construction. A central registry had to decide who
  owns "ETH"; the previous version needed (minter, denom id) keys and a tag
  counter so a squatter could not block a bridge, and still let lookalikes
  sit next to the real token. With the units in the owner realm, the
  grc20reg key carries the owner's path, which nobody else can register
  under.
- Nothing global to govern. No registry state, no admin, no upgrade path to
  agree on: each owner deploys and upgrades its own realm.
- One less hop: an owner calls a p/ package, not another realm, and its own
  entry points are the grc20 entry points of its unit tokens.

## Alternatives

- grc20 v1 in uint256 everywhere (#6388): exact and simple at the bridge,
  but every consumer handles uint256 and ecosystem tooling splits between v0
  and v1.
- E10 style fixed-decimal wrapper on the Ethereum side (gno-realms ADR 0005):
  one lossy precision chosen up front, dust on every transfer, one cap.
  Units here choose precision per holder and per use, and no value is lost.
- A central registry realm (`r/nt/denoms`, the previous design in this
  branch): one realm held every denom keyed by (minter, denom id), gave each
  a tag (`mETH-1`) so grc20reg keys stayed unique, and minted every unit
  token under its own path. It worked, but grc20reg could not show which
  minter stood behind `mETH-1`, the tag uglified every symbol, and the realm
  was one more piece of shared state to govern. Dropped for this design.

## Costs

- A unit's int64 supply is shared by all its holders, so the finest units fill
  up first: aETH holds 9.2 ETH in total, fETH about 9,223 ETH. Nothing is lost
  (a receive falls back to uint256), but pools and apps should use a coarser
  canonical unit such as nETH (9 decimals, 9.2e9 ETH).
- Liquidity splits across units unless the ecosystem settles on one canonical
  unit per token for pools (uETH for ETH, BTC or mBTC for BTC).
- Dust below the smallest unit stays in uint256: movable and bridgeable
  through the owner's entry points, not tradable as grc20.
- IBC forwarding of a unit needs the conversion undone first (Unwrap, then
  send back to the bridge, which burns its own balance): the bridge packet
  carries base units.
- Each unit token has 0 grc20 decimals: the unit is in the symbol, not in a
  decimals field.
- Gas, one transaction each, from a mock owner realm, as printed by
  `gno.land/pkg/integration/testdata/nt_units_owner_realm_gas.txtar`:

  | call | gas used |
  |---|---|
  | baseline: foo20 (grc20 v0) Transfer to a new holder | 6,405,119 |
  | Mint 1.5e18 base units | 9,571,625 |
  | first Wrap into a unit (creates and registers its token) | 15,334,079 |
  | Wrap | 11,209,011 |
  | first Convert into a unit (creates and registers its token) | 15,260,905 |
  | Convert | 9,787,163 |
  | Unwrap | 11,400,193 |
  | uint256 Transfer to a new holder | 9,727,105 |
  | unit token transfer to a new holder | 8,610,832 |
  | receive (MintWrapped) into an existing unit | 13,661,207 |
  | send uint256 back to the bridge | 10,400,777 |
  | Burn (bridge's own balance) | 10,620,617 |

  Against the same txtar on `p/onbloc/uint256/v0`, every uint256 call is
  2 to 8 percent cheaper; Convert, which touches no uint256, moved 2
  percent up, from package loading.

  A unit token transfer costs about 1.4x a plain foo20 transfer, since it
  goes through the owner realm's entry point and the Family.

## Example realm

`gno.land/r/docs/u256units` is the model to copy: a realm that owns one
18-decimal demo denom with no value (DEMO) and embeds a Family exactly as a
bridge would. Its faucet mints 1.5 DEMO once per address, capped at 10,000
claims; Wrap, Unwrap, Convert, TransferUnit and the uint256 Transfer act for
`cur.Previous()` only, and unit tokens are created and registered in grc20reg
on first use. Its page shows the unit table (DEMO, mDEMO, uDEMO, the
counterparts of ETH, mETH, uETH, down to aDEMO for wei), the totals, the
invariant and a txlink for each action; `:balance/<address>` shows one
holder.

## How the gno-realms transfer app could use it (sketch)

This section is a sketch, not a tested integration. gno-realms master
already uses native uint256 (allinbits/gno-realms#85, merged 2026-11-16) and
mints grc20 v1 vouchers. The transfer app would keep one Family per denom
trace in its own state, and credit unit tokens instead of v1 vouchers.

```go
var families avl.Tree // denom trace -> *units.Family, never returned

// OnRecvPacket: the first packet of a trace creates its Family, then the
// receiver is credited, wrapped into the canonical unit.
fam := familyFor(trace, "Ether", "ETH", 18)
ensure(cur, fam, "uETH") // creates and registers gno.land/r/<app>.uETH once
fam.MintWrapped(receiver, amount, "uETH")

// Send back to Ethereum: the user approves the app on uETH so it pulls and
// unwraps as itself, or unwraps and transfers the uint256 to the app; the
// app burns its own balance and sends the packet in base units.
fam.Burn(appAddress, amount)
```

The receive stays all or nothing on the uint256 side: dust below one uETH,
or an amount past the unit's int64 cap, stays in the receiver's uint256
balance, never lost, and can be sent back as is.
