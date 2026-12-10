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

- `gno.land/p/moul/u256ledger/v0`: one denom's uint256 balances, minted,
  burned and a locked escrow. Every mutation refuses overflow and underflow.
- `gno.land/p/moul/units/v0`: from a denom with D decimals, derive one unit
  every 3 decimals, from G (1e9 whole) down to the finest SI step that is a
  whole number of base units: GETH ... ETH, mETH, uETH ... aETH; for BTC (8)
  GBTC ... BTC, mBTC, uBTC. A unit at exponent e is worth 10^(D-e) base
  units. Each unit token counts its own unit, so its grc20 decimals are 0 and
  a wallet shows "1500 mETH". Wrap locks amount x 10^(D-e) and mints; Unwrap
  burns and unlocks; Convert floors, leaves the remainder in the source unit
  and returns both. Anything that would overflow a unit's int64 supply is
  refused before state changes.
- `gno.land/r/moul/denoms/v0`: the registry. `Register` makes the caller
  (`cur.Previous()`) the denom's minter and reserves every unit symbol.
  `Mint`, `Burn`, `MintWrapped` are minter only. `Wrap`, `Unwrap`, `Convert`,
  `Transfer`, `TransferUnit`, `ApproveUnit` act on `cur.Previous()`'s own
  balance. Unit tokens are created on first use with `grc20.NewToken` and
  listed in `r/nt/grc20reg/v0`, so gnoswap and wallets see normal grc20.

Invariant, checked by `CheckInvariant` and tested over a pseudo-random
sequence: sum over units of supply x 10^(D-e) equals the escrow, and free
uint256 balances plus the escrow equal minted minus burned.

Authorisation is identity based: every check reads `cur.Previous()`, so a
realm calling through another realm acts as that intermediate realm and can
only spend what that realm holds. No function takes a `realm` argument.

uint256 library: `gno.land/p/gnoswap/uint256/v1` is not in `examples/` on
master, so this uses `gno.land/p/onbloc/uint256/v0`. Every Div uses fresh,
non-aliased operands (aliased Div/Mod are known to corrupt results).

Paths are under `p/moul` and `r/moul`, deployable on gnoland-1 after genesis
(`p/nt` is genesis only).

## How the gno-realms transfer app would use it

Today the ICS20 receive path mints a grc20 v1 voucher. With the registry, the
transfer app registers each voucher denom once and mints into it:

```go
// once per new denom trace, when the first packet arrives
denoms.Register(cross(cur), "Ether (IBC)", "ETH", 18)

// OnRecvPacket: credit the receiver, wrapped into the canonical unit
denoms.MintWrapped(cross(cur), "ETH", receiver, amountDecimalString, "uETH")

// Send back to Ethereum: the user first unwraps into uint256 (or the app
// pulls units through an allowance and unwraps them as itself), then the app
// burns the uint256 amount and sends the packet.
denoms.Burn(cross(cur), "ETH", sender, amountDecimalString)
```

The receive stays all or nothing: `MintWrapped` either mints the full amount
or panics; dust below one uETH stays in the receiver's uint256 balance, never
lost, and can be sent back as is.

## Alternatives

- grc20 v1 everywhere (#6388): exact and simple at the bridge, but every
  consumer handles uint256 and ecosystem tooling splits between v0 and v1.
- E10 style fixed-decimal wrapper on the Ethereum side (gno-realms ADR 0005):
  one lossy precision chosen up front, dust on every transfer, one cap.
  Units here choose precision per holder and per use, and no value is lost.
- One int64 token with large decimals: hits the int64 cap for any real
  supply.

## Costs

- Liquidity splits across units unless the ecosystem settles on one canonical
  unit per token for pools (uETH for ETH, BTC or mBTC for BTC).
- Dust below the smallest unit stays in uint256; it is movable and
  bridgeable, but not tradable as grc20.
- IBC forwarding of a unit needs the conversion undone first (Unwrap, then
  Burn and send): the bridge packet carries base units.
- Symbols are first come first served in one registry namespace; a squatter
  can register "ETH" before the bridge. An allowlist or a bridge-prefixed
  namespace is an open question.
- Gas, measured with `gno.land/pkg/integration/testdata/moul_denoms_gas.txtar`:
  first Wrap into a unit (creates and registers its token) 18.27M, Wrap
  14.09M, first Convert into a new unit 17.54M, Convert 11.74M, Unwrap 13.91M,
  uint256 Transfer to a new holder 11.16M.
