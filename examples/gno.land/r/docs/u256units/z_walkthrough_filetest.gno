// A walk through the demo, the way a user clicks it on gnoweb: claim from the
// faucet, wrap into mDEMO and uDEMO, convert, unwrap, send a unit token, then
// the refusals, the home page and one address's balance page. The invariant
// is checked after every step.

// PKGPATH: gno.land/r/docs/main
package main

import (
	"testing"

	"gno.land/p/nt/testutils/v0"
	"gno.land/r/docs/u256units"
	"gno.land/r/nt/grc20reg/v0"
)

func step(name string) {
	println(name, "invariant:", u256units.CheckInvariant())
}

func main(cur realm) {
	alice := testutils.TestAddress("alice")
	bob := testutils.TestAddress("bob")

	testing.SetRealm(testing.NewUserRealm(alice))
	u256units.Faucet(cross(cur))
	step("faucet: " + u256units.BalanceOf(alice))

	u256units.Wrap(cross(cur), "mDEMO", 1000)
	step("wrap 1000 mDEMO:")
	u256units.Wrap(cross(cur), "uDEMO", 400000)
	step("wrap 400000 uDEMO:")
	println("uint256 left:", u256units.BalanceOf(alice))

	out, rem := u256units.Convert(cross(cur), "uDEMO", "mDEMO", 1234)
	println("convert 1234 uDEMO -> mDEMO:", out, "out,", rem, "left in uDEMO")
	step("convert:")

	u256units.Unwrap(cross(cur), "mDEMO", 1)
	step("unwrap 1 mDEMO:")

	u256units.TransferUnit(cross(cur), "uDEMO", bob, 5)
	step("send 5 uDEMO to bob:")
	println("bob uDEMO:", u256units.UnitBalanceOf("uDEMO", bob))

	// Any grc20 app finds the unit token under the realm's path.
	println("grc20reg:", grc20reg.MustGet("gno.land/r/docs/u256units.mDEMO").GetName())

	// Refusals.
	println("second claim:", revive(func() { u256units.Faucet(cross(cur)) }))
	println("unknown unit:", revive(func() { u256units.Wrap(cross(cur), "kDEMO", 1) }))
	println("over balance:", revive(func() { u256units.Unwrap(cross(cur), "mDEMO", 5000) }))
	step("after refusals:")

	println()
	println(u256units.Render(""))
	println(u256units.Render("balance/" + alice.String()))
}

// Output:
// faucet: 1500000000000000000 invariant: true
// wrap 1000 mDEMO: invariant: true
// wrap 400000 uDEMO: invariant: true
// uint256 left: 100000000000000000
// convert 1234 uDEMO -> mDEMO: 1 out, 234 left in uDEMO
// convert: invariant: true
// unwrap 1 mDEMO: invariant: true
// send 5 uDEMO to bob: invariant: true
// bob uDEMO: 5
// grc20reg: Demo uint256 token, no value (mDEMO)
// second claim: u256units: faucet already claimed by this address
// unknown unit: units: unknown unit
// over balance: insufficient balance
// after refusals: invariant: true
//
// # uint256 units: a demo token with no value
//
// This realm owns **DEMO**, an 18-decimal token with **no value**, and plays the role of an IBC bridge: uint256 stays at the edge, inside the realm that owns the token, and the rest of gno gets plain int64 grc20 tokens, one per SI unit, at an exact fixed rate. It embeds [p/nt/units](/p/nt/units/v0) exactly as a bridge would.
//
// > Int64 is sufficiently large to handle human numbers; for everything else, use denom conversions.
// >
// > [PHILOSOPHY.md, Token Philosophy](https://github.com/gnolang/gno/blob/master/PHILOSOPHY.md#token-philosophy)
//
// An 18-decimal token overflows int64 at about 9.22 tokens in base units. Counted in mDEMO, an int64 holds 9.2e15 tokens; in uDEMO, 9.2e12.
//
// ## Units
//
// Each unit token has 0 grc20 decimals: one atom of mDEMO is one milli-DEMO.
//
// | Unit | Like | Base units per unit | Supply | grc20reg key |
// |---|---|---|---|---|
// | DEMO | ETH | 1000000000000000000 | 0 | created on first Wrap |
// | mDEMO | mETH, milli-ether | 1000000000000000 | 1000 | `gno.land/r/docs/u256units.mDEMO` |
// | uDEMO | uETH, micro-ether | 1000000000000 | 399000 | `gno.land/r/docs/u256units.uDEMO` |
// | nDEMO | nETH, gwei | 1000000000 | 0 | created on first Wrap |
// | pDEMO | pETH | 1000000 | 0 | created on first Wrap |
// | fDEMO | fETH | 1000 | 0 | created on first Wrap |
// | aDEMO | aETH, wei | 1 | 0 | created on first Wrap |
//
// ## Totals
//
// - Minted: 1.5 DEMO (1500000000000000000 base units)
// - Locked behind unit tokens: 1.399 DEMO
// - Free uint256 balances: 0.101 DEMO
// - uint256 accounts: 1
// - Faucet claims: 1 of 10000
//
// ## Invariant
//
// [Check it](/r/docs/u256units:invariant): it walks every uint256 holder, so it has its own page.
//
// ## Try it
//
// 1. [Claim 1.5 DEMO](/r/docs/u256units$help&func=Faucet), once per address.
// 2. [Wrap 1000 mDEMO](/r/docs/u256units$help&func=Wrap&amount=1000&unit=mDEMO): locks 1 DEMO of your uint256 balance.
// 3. [Wrap 400000 uDEMO](/r/docs/u256units$help&func=Wrap&amount=400000&unit=uDEMO).
// 4. [Convert 1234 uDEMO to mDEMO](/r/docs/u256units$help&func=Convert&amount=1234&from=uDEMO&to=mDEMO): you get 1 mDEMO, the 234 uDEMO left stay.
// 5. [Unwrap 1 mDEMO](/r/docs/u256units$help&func=Unwrap&amount=1&unit=mDEMO) back to uint256.
// 6. [Send uDEMO](/r/docs/u256units$help&func=TransferUnit&amount=5&to=&unit=uDEMO) or [send uint256 base units](/r/docs/u256units$help&func=Transfer&amount=1000&to=).
// 7. See one address: `/r/docs/u256units:balance/<address>`.
//
// ## How it is built
//
// The realm keeps one `*units.Family` in an unexported variable and never returns it. Every entry point acts for `cur.Previous().Address()` only. A unit token is created on first use and registered by the realm itself, since a p/ package cannot cross:
//
// ```go
// func ensure(cur realm, unit string) {
// 	tok, created, err := demo.Ensure(unit, cur)
// 	check(err)
// 	if created {
// 		grc20reg.Register(cross(cur), tok, "")
// 	}
// }
// ```
//
// Design and costs: [ADR pr6608](https://github.com/gnolang/gno/blob/master/gno.land/adr/pr6608_u256_unit_wrappers.md).
//
// # Balance of g1v9kxjcm9ta047h6lta047h6lta047h6lzd40gh
//
// | Holding | Amount | Value in DEMO |
// |---|---|---|
// | uint256 base units | 101000000000000000 | 0.101 |
// | mDEMO | 1000 | 1 |
// | uDEMO | 398995 | 0.398995 |
//
// Total: 1.499995 DEMO.
//
// [Back](/r/docs/u256units)
