# uint256 denoms with automatic int64 grc20 unit wrappers

## Problem

An 18-decimal ERC20 overflows int64 at about 9.22 tokens. gno coins and grc20
v0 are int64. The IBC Ethereum bridge (gnolang/gno#6375, allinbits/gno-realms)
answers this with native uint256 (#6387) and a uint256 grc20 v1 (#6388), and
gno-realms ADR 0005 dropped an earlier 6-decimal wrapper on the Ethereum side
(E10) because of dust and the 18-decimal cap.

Making grc20 v1 the token every gno app must handle pushes uint256 into DEXes,
wallets and every realm that only ever needs readable int64 numbers. uint256 is
only needed where denoms meet: at the bridge.

## Design

Keep uint256 at the boundary and give gno plain int64 grc20 tokens, one per SI
unit, at an exact fixed rate.

- `gno.land/p/nt/u256ledger/v0`: one denom's uint256 balances, minted,
  burned and a locked escrow. Every mutation refuses overflow and underflow.
- `gno.land/p/nt/units/v0`: from a denom with D decimals, derive one unit
  every 3 decimals, from the whole token down to the finest SI step that is a
  whole number of base units: ETH, mETH, uETH, nETH, pETH, fETH, aETH; for
  BTC (8) BTC, mBTC, uBTC. A unit at exponent e is worth 10^(D-e) base
  units. Wrap locks amount x 10^(D-e) and mints; Unwrap burns and unlocks;
  Convert floors, leaves the remainder in the source unit and returns both.
  Anything that would overflow a unit's int64 supply is refused before state
  changes. A Family never hands out its ledgers: base and unit moves go
  through its own methods, so a getter returning a *Unit or *Token cannot leak
  mint power. A *Family can (it exports Mint, Burn and Transfer): a realm must
  never return one.
- `gno.land/r/nt/denoms/v0`: the registry, described below.

### Denom identity

A denom is (minter, denom id). `Register(id, name, symbol, decimals)` makes
the caller (`cur.Previous()`) the minter of `(caller, id)`. `Mint`,
`MintWrapped` and `Burn` take only the id and always resolve it in the
caller's own namespace, so no one can register a denom first and block or
mint into a bridge's denom: a squatter only ever fills its own namespace. A
squatter can still register a lookalike (same name and symbol, possibly an
earlier tag) under the same realm path; grc20reg and gnoswap do not show the
minter, so wallets and apps must check `DenomOf` before trusting a unit. The key
is the minter's address, which for a realm is derived one to one from its
realm path; Render shows the realm path, or the address for a user minter.

The id is up to 128 characters of `[A-Za-z0-9/:._-]` starting with a letter
or digit, so an ICS20 trace fits as is: `transfer/channel-0/0xc02a...` or
`ibc/<64 hex>`. The display symbol and name are metadata and not unique:
two USDC from two channels, or a self-minted USDC next to a bridged one, are
distinct denoms. Render and the denom queries name the minter next to the
denom; the unit tokens themselves, as grc20reg lists them, do not.

Each denom gets a registry-wide tag (a base 36 counter), and its unit token
symbols end with it: `mETH-1`, `uETH-1`. grc20reg keys a token by
`realm path . symbol`, and every unit token is created by this realm, so the
tag is what makes the key unique per (minter, denom id, unit). Symbols are
alphanumeric and the tag follows a dash, so two denoms can never produce the
same token symbol. The tag costs symbol length: Register refuses a denom
whose longest unit token symbol would pass grc20's 11 characters, so a
6-letter symbol fits up to tag `zzz` (46655 denoms) on an 18-decimal token.

### Units

No unit above the whole token. METH (mega) and mETH (milli) differ only by
case, and an int64 of whole tokens already counts 9.2e18 of them, more than
any supply.

Each unit token counts its own unit with 0 grc20 decimals, so a wallet shows
"1500 mETH-1" and the symbol says what one atom is. The alternative, one
token with decimals, puts the true unit in a decimals field that wallets
render differently, and a kilo unit with negative decimals is impossible in
grc20 anyway.

BTC's finest unit is uBTC (100 sat). Dust below a denom's finest unit (1
uBTC for BTC) stays in uint256: movable and bridgeable, not tradable as
grc20.

### Entry points

`Transfer(minter, id, to, amount)` moves uint256. `Wrap`, `Unwrap`,
`Convert`, `TransferUnit`, `ApproveUnit` take a unit token symbol, which
names one unit of one denom, and act on `cur.Previous()`'s own balance. Unit
tokens are created on first use with `grc20.NewToken` and listed in
`r/nt/grc20reg/v0`, so gnoswap and wallets see normal grc20.

`MintWrapped(id, to, amount, unit)` is the bridge receive: it mints and wraps
in one call. It never fails on the unit's int64 cap: if wrapping would
overflow the unit's supply, the whole amount stays in `to`'s uint256 balance,
the call returns 0 and the Mint event carries `fallback=supply_overflow`.

`Burn(id, amount)` burns only the minter's own uint256 balance. The safe
return path is a pull: the holder approves the minter on the unit token, the
minter pulls it through grc20reg, unwraps as itself and burns, in one tx.
Unwrapping then transferring uint256 to the minter takes two txs, so the app
must track who sent what. Dust below the smallest unit has no pull path yet,
since uint256 balances have no allowance.

Render lists denoms 20 per page with `?page=N` links, and shows one denom at
`<minter address>/<denom id>`.

Invariant, checked by `CheckInvariant` and tested over a pseudo-random
sequence: sum over units of supply x 10^(D-e) equals the escrow, and free
uint256 balances plus the escrow equal minted minus burned.

Authorisation is identity based: every check reads `cur.Previous()`, so a
realm calling through another realm acts as that intermediate realm and can
only spend what that realm holds. No function takes a `realm` argument.

uint256 library: `gno.land/p/gnoswap/uint256/v1` is not in `examples/` on
master, so this uses `gno.land/p/onbloc/uint256/v0`. Every Div uses fresh,
non-aliased operands (aliased Div/Mod are known to corrupt results).

Paths are under `p/nt` and `r/nt`, next to `p/nt/grc20` and `r/nt/grc20reg`.
The `nt` namespace is registered at genesis, so deploying them on gnoland-1
needs its key holder or a GovDAO decision; on a fresh chain they go in genesis.

## How the gno-realms transfer app could use it (sketch)

This section is a sketch, not a tested integration. gno-realms master
already uses native uint256 (allinbits/gno-realms#85, merged 2026-11-16) and
mints grc20 v1 vouchers. The adapter keeps that uint256 accounting, native or
a p/ uint256 library, and only changes what it credits: instead of minting a
grc20 v1 voucher it calls `denoms` with the ICS20 denom trace as denom id.

```go
// once per new denom trace, when the first packet arrives
tag := denoms.Register(cross(cur), trace, "Ether (IBC)", "ETH", 18)

// OnRecvPacket: credit the receiver, wrapped into the canonical unit
denoms.MintWrapped(cross(cur), trace, receiver, amountDecimalString, "uETH")

// Send back to Ethereum: the user unwraps and transfers the uint256 to the
// app, or approves the app on uETH-<tag> so it pulls and unwraps as itself;
// then the app burns its own balance and sends the packet.
denoms.Burn(cross(cur), trace, amountDecimalString)
```

The receive stays all or nothing on the uint256 side: dust below one uETH
stays in the receiver's uint256 balance, never lost, and can be sent back as
is.

## Alternatives

- grc20 v1 everywhere (#6388): exact and simple at the bridge, but every
  consumer handles uint256 and ecosystem tooling splits between v0 and v1.
- E10 style fixed-decimal wrapper on the Ethereum side (gno-realms ADR 0005):
  one lossy precision chosen up front, dust on every transfer, one cap.
  Units here choose precision per holder and per use, and no value is lost.
- One int64 token with large decimals: hits the int64 cap for any real
  supply.
- Symbol-keyed denoms, first come first served: the previous version. A
  squatter could register "ETH" before the bridge, and two channels' USDC
  collided. Replaced by (minter, denom id).

## Costs

- Liquidity splits across units unless the ecosystem settles on one canonical
  unit per token for pools (uETH for ETH, BTC or mBTC for BTC).
- Unit token symbols carry a tag (`uETH-1`), less pretty than `uETH`, but
  honest: no one can own the bare symbol.
- Dust below the smallest unit stays in uint256.
- IBC forwarding of a unit needs the conversion undone first (Unwrap, then
  transfer to the bridge, which burns): the bridge packet carries base units.
- Gas, one transaction each, as printed by
  `gno.land/pkg/integration/testdata/nt_denoms_gas.txtar`:

  | call | gas used |
  |---|---|
  | baseline: foo20 (grc20 v0) Transfer to a new holder | 6,405,119 |
  | Register (18 decimals, ICS20 id) | 23,266,217 |
  | Mint | 11,042,359 |
  | first Wrap into a unit (creates and registers its token) | 17,774,652 |
  | Wrap | 12,935,642 |
  | first Convert into a new unit | 17,897,776 |
  | Convert | 11,411,996 |
  | Unwrap | 12,817,205 |
  | uint256 Transfer to a new holder | 11,202,648 |
  | TransferUnit to a new holder | 9,882,091 |
  | MintWrapped into an existing unit | 15,350,601 |
  | Burn (own balance) | 11,655,804 |
