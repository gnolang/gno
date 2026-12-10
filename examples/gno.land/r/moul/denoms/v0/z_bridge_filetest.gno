// A mock bridge realm registers an 18-decimal denom, mints 1.5e18 base units
// to itself and wraps them into mETH and uETH, then delivers a user transfer
// straight into uETH with MintWrapped.

// PKGPATH: gno.land/r/test/ethbridge
package ethbridge

import (
	"chain"

	"gno.land/p/nt/testutils/v0"
	denoms "gno.land/r/moul/denoms/v0"
)

func main(cur realm) {
	self := chain.PackageAddress("gno.land/r/test/ethbridge")
	user := testutils.TestAddress("user")

	denoms.Register(cross(cur), "Ether", "ETH", 18)
	denoms.Mint(cross(cur), "ETH", self, "1500000000000000000")
	denoms.Wrap(cross(cur), "mETH", 1000)
	denoms.Wrap(cross(cur), "uETH", 500000)
	println(denoms.UnitBalanceOf("mETH", self), denoms.UnitBalanceOf("uETH", self), denoms.BalanceOf("ETH", self))

	// Receive path: 0.25 ETH plus 7 wei of dust for user.
	n := denoms.MintWrapped(cross(cur), "ETH", user, "250000000000000007", "uETH")
	println(n, denoms.UnitBalanceOf("uETH", user), denoms.BalanceOf("ETH", user))

	println(denoms.TotalSupply("ETH"), denoms.Locked("ETH"), denoms.CheckInvariant("ETH"))
	println(denoms.UnitTokenKey("uETH"))
}

// Output:
// 1000 500000 0
// 250000 250000 7
// 1750000000000000007 1750000000000000000 true
// gno.land/r/moul/denoms/v0.uETH
