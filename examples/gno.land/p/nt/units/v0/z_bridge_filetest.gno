// A mock bridge realm owns an 18-decimal ETH-like denom. It embeds a units
// Family, mints 1.5e18 base units to itself and wraps them into mETH and
// uETH, creating each unit token on demand and registering it in grc20reg
// under its own realm path. It converts, unwraps, delivers a receive that
// falls back to uint256, burns only its own balance and checks the
// invariant.

// PKGPATH: gno.land/r/test/ethbridge
package ethbridge

import (
	"chain"

	u256 "gno.land/p/gnoswap/uint256/v1"
	"gno.land/p/nt/testutils/v0"
	"gno.land/p/nt/units/v0"
	"gno.land/r/nt/grc20reg/v0"
)

// eth stays unexported: a realm never hands out its Family.
var eth *units.Family

func init() {
	f, err := units.NewFamily("Ether", "ETH", 18, "")
	if err != nil {
		panic(err)
	}
	eth = f
}

// ensure creates a unit token on first use and registers it under this
// realm's path.
func ensure(cur realm, unit string) {
	tok, created, err := eth.Ensure(unit, cur)
	check(err)
	if created {
		println("registered", grc20reg.Register(cross(cur), tok, ""))
	}
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}

func main(cur realm) {
	self := chain.PackageAddress("gno.land/r/test/ethbridge")
	user := testutils.TestAddress("user")

	check(eth.Mint(self, u256.MustFromDecimal("1500000000000000000")))
	ensure(cur, "mETH")
	check(eth.Wrap(self, "mETH", 1000))
	ensure(cur, "uETH")
	check(eth.Wrap(self, "uETH", 500000))
	m, _ := eth.Unit("mETH")
	u, _ := eth.Unit("uETH")
	println(m.Token().BalanceOf(self), u.Token().BalanceOf(self), eth.BalanceOf(self).Dec())

	// grc20reg lists the unit tokens under this realm's path.
	println(grc20reg.Get("gno.land/r/test/ethbridge.uETH").GetName())

	// Convert: 1234 uETH into mETH floors to 1 mETH; 1000 uETH are burned
	// and the 234 left stay in uETH.
	out, rem, err := eth.Convert(self, "uETH", "mETH", 1234)
	check(err)
	println(out, rem, m.Token().BalanceOf(self), u.Token().BalanceOf(self))

	// Unwrap 1 mETH back to uint256.
	check(eth.Unwrap(self, "mETH", 1))
	println(eth.BalanceOf(self).Dec())

	// Receive: 0.25 ETH plus 7 wei of dust for user, wrapped into uETH.
	n, fb, err := eth.MintWrapped(user, u256.MustFromDecimal("250000000000000007"), "uETH")
	check(err)
	println(n, fb, u.Token().BalanceOf(user), eth.BalanceOf(user).Dec())

	// Receive past aETH's int64 cap (10 ETH is 1e19 aETH): it falls back to
	// the uint256 balance instead of failing.
	ensure(cur, "aETH")
	n, fb, err = eth.MintWrapped(user, u256.MustFromDecimal("10000000000000000000"), "aETH")
	check(err)
	println(n, fb, eth.BalanceOf(user).Dec())

	// The bridge burns only its own balance.
	check(eth.Burn(self, u256.MustFromDecimal("1000000000000000")))

	println(eth.TotalSupply().Dec(), eth.Locked().Dec(), eth.CheckInvariant())
}

// Output:
// registered gno.land/r/test/ethbridge.mETH
// registered gno.land/r/test/ethbridge.uETH
// 1000 500000 0
// Ether (uETH)
// 1 234 1001 499000
// 1000000000000000
// 250000 false 250000 7
// registered gno.land/r/test/ethbridge.aETH
// 0 true 10000000000000000007
// 11749000000000000007 1749000000000000000 true
