// A mock bridge realm registers an 18-decimal denom under an ICS20 style id,
// mints 1.5e18 base units to itself and wraps them into mETH and uETH, then
// delivers a user transfer straight into uETH with MintWrapped. The user
// sends 0.1 ETH back: unwrap, transfer to the bridge, the bridge burns its
// own balance.

// PKGPATH: gno.land/r/test/ethbridge
package ethbridge

import (
	"chain"

	"gno.land/p/nt/testutils/v0"
	denoms "gno.land/r/moul/denoms/v0"
)

const id = "transfer/channel-0/0xc02aaa39b223fe8d0a0e5c4f27ead9083c756cc2"

func main(cur realm) {
	self := chain.PackageAddress("gno.land/r/test/ethbridge")
	user := testutils.TestAddress("user")

	tag := denoms.Register(cross(cur), id, "Ether", "ETH", 18)
	milli, micro := "mETH-"+tag, "uETH-"+tag
	denoms.Mint(cross(cur), id, self, "1500000000000000000")
	denoms.Wrap(cross(cur), milli, 1000)
	denoms.Wrap(cross(cur), micro, 500000)
	println(denoms.UnitBalanceOf(milli, self), denoms.UnitBalanceOf(micro, self), denoms.BalanceOf(self, id, self))

	// Receive path: 0.25 ETH plus 7 wei of dust for user.
	n := denoms.MintWrapped(cross(cur), id, user, "250000000000000007", "uETH")
	println(n, denoms.UnitBalanceOf(micro, user), denoms.BalanceOf(self, id, user))

	// Return path, bridge side: it unwraps what it holds and burns its own.
	denoms.Unwrap(cross(cur), micro, 100000)
	denoms.Burn(cross(cur), id, "100000000000000000")

	println(denoms.TotalSupply(self, id), denoms.Locked(self, id), denoms.CheckInvariant(self, id))
	println(denoms.UnitTokenKey(micro))
	println(denoms.Units(self, id))
}

// Output:
// 1000 500000 0
// 250000 250000 7
// 1650000000000000007 1650000000000000000 true
// gno.land/r/moul/denoms/v0.uETH-1
// ETH-1,mETH-1,uETH-1,nETH-1,pETH-1,fETH-1,aETH-1
