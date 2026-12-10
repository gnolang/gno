package denoms

import (
	"chain"
	"strings"
	"testing"

	"gno.land/p/nt/testutils/v0"
	"gno.land/p/nt/uassert/v0"
	"gno.land/p/nt/urequire/v0"
	"gno.land/r/nt/grc20reg/v0"
)

const bridgePath = "gno.land/r/test/bridge"

var (
	alice  = testutils.TestAddress("alice")
	bob    = testutils.TestAddress("bob")
	bridge = chain.PackageAddress(bridgePath)
)

func TestRegisterAndMint(cur realm, t *testing.T) {
	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	Register(cross(cur), "Wrapped Bitcoin", "WBTC", 8)
	uassert.Equal(t, bridge, Minter("WBTC"))
	uassert.Equal(t, "GWBTC,MWBTC,kWBTC,WBTC,mWBTC,uWBTC", Units("WBTC"))

	Mint(cross(cur), "WBTC", alice, "150000000")
	uassert.Equal(t, "150000000", BalanceOf("WBTC", alice))
	uassert.Equal(t, "150000000", TotalSupply("WBTC"))

	// Duplicate symbol, and a symbol that is already a unit of another denom.
	uassert.AbortsContains(t, cur, "already reserved", func() {
		Register(cross(cur), "Again", "WBTC", 8)
	})
	uassert.AbortsContains(t, cur, "already reserved", func() {
		Register(cross(cur), "Squat", "mWBTC", 6)
	})
	uassert.AbortsContains(t, cur, "invalid symbol", func() {
		Register(cross(cur), "Bad", "W.BTC", 6)
	})

	// Only the minter mints and burns, users and other realms are refused.
	testing.SetRealm(testing.NewUserRealm(alice))
	uassert.AbortsContains(t, cur, "not the minter", func() {
		Mint(cross(cur), "WBTC", alice, "1")
	})
	testing.SetRealm(testing.NewCodeRealm("gno.land/r/test/evil"))
	uassert.AbortsContains(t, cur, "not the minter", func() {
		Burn(cross(cur), "WBTC", alice, "1")
	})
	uassert.AbortsContains(t, cur, "unknown denom", func() {
		Mint(cross(cur), "NOPE", alice, "1")
	})

	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	Burn(cross(cur), "WBTC", alice, "50000000")
	uassert.Equal(t, "100000000", TotalSupply("WBTC"))
	uassert.True(t, CheckInvariant("WBTC"))
}

func TestWrapConvertUnwrap(cur realm, t *testing.T) {
	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	Register(cross(cur), "Test Dollar", "TUSD", 6)
	Mint(cross(cur), "TUSD", alice, "12345678")

	testing.SetRealm(testing.NewUserRealm(alice))
	uassert.Equal(t, "", UnitTokenKey("mTUSD"))
	Wrap(cross(cur), "mTUSD", 12345)
	uassert.Equal(t, int64(12345), UnitBalanceOf("mTUSD", alice))
	uassert.Equal(t, "678", BalanceOf("TUSD", alice))
	uassert.Equal(t, "12345000", Locked("TUSD"))

	// The unit is a plain grc20 in the mainnet registry.
	key := UnitTokenKey("mTUSD")
	uassert.Equal(t, "gno.land/r/moul/denoms/v0.mTUSD", key)
	tok := grc20reg.MustGet(key)
	uassert.Equal(t, int64(12345), tok.BalanceOf(alice))
	uassert.Equal(t, 0, tok.GetDecimals())

	out, rem := Convert(cross(cur), "mTUSD", "TUSD", 12345)
	uassert.Equal(t, int64(12), out)
	uassert.Equal(t, int64(345), rem)
	uassert.Equal(t, int64(345), UnitBalanceOf("mTUSD", alice))
	uassert.Equal(t, int64(12), UnitBalanceOf("TUSD", alice))

	q, r := Quote("TUSD", "uTUSD", 2)
	uassert.Equal(t, int64(2000000), q)
	uassert.Equal(t, int64(0), r)

	Unwrap(cross(cur), "TUSD", 2)
	uassert.Equal(t, "2000678", BalanceOf("TUSD", alice))
	uassert.True(t, CheckInvariant("TUSD"))

	// Refusals.
	uassert.AbortsContains(t, cur, "below one target unit", func() {
		Convert(cross(cur), "mTUSD", "TUSD", 345)
	})
	uassert.AbortsContains(t, cur, "unknown unit", func() {
		Wrap(cross(cur), "xTUSD", 1)
	})
	uassert.AbortsContains(t, cur, "unknown unit", func() {
		Convert(cross(cur), "mTUSD", "uWBTC2", 1)
	})
	uassert.AbortsContains(t, cur, "insufficient balance", func() {
		Wrap(cross(cur), "TUSD", 3)
	})
	uassert.AbortsContains(t, cur, "amount must be positive", func() {
		Wrap(cross(cur), "uTUSD", 0)
	})
	uassert.AbortsContains(t, cur, "invalid amount", func() {
		Transfer(cross(cur), "TUSD", bob, "-1")
	})
	uassert.True(t, CheckInvariant("TUSD"))
}

func TestTransfers(cur realm, t *testing.T) {
	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	Register(cross(cur), "Transfer Coin", "TRC", 3)
	Mint(cross(cur), "TRC", alice, "5000")

	testing.SetRealm(testing.NewUserRealm(alice))
	Transfer(cross(cur), "TRC", bob, "1000")
	uassert.Equal(t, "4000", BalanceOf("TRC", alice))
	uassert.Equal(t, "1000", BalanceOf("TRC", bob))

	Wrap(cross(cur), "TRC", 3)
	TransferUnit(cross(cur), "TRC", bob, 1)
	uassert.Equal(t, int64(1), UnitBalanceOf("TRC", bob))

	// A DEX pool realm spends an allowance through grc20reg.
	pool := chain.PackageAddress("gno.land/r/test/pool")
	ApproveUnit(cross(cur), "TRC", pool, 2)
	testing.SetRealm(testing.NewCodeRealm("gno.land/r/test/pool"))
	grc20reg.TransferFrom(0, cur, UnitTokenKey("TRC"), alice, pool, 2)
	uassert.Equal(t, int64(2), UnitBalanceOf("TRC", pool))
	uassert.Equal(t, int64(0), UnitBalanceOf("TRC", alice))

	uassert.AbortsContains(t, cur, "not created yet", func() {
		TransferUnit(cross(cur), "kTRC", bob, 1)
	})
	uassert.True(t, CheckInvariant("TRC"))
}

// TestIntermediateRealmActsAsItself pins that a realm calling in on behalf of
// a signing user spends its own balance, never the user's.
func TestIntermediateRealmActsAsItself(cur realm, t *testing.T) {
	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	Register(cross(cur), "Deputy Coin", "DPC", 6)
	Mint(cross(cur), "DPC", alice, "1000000")

	testing.SetOriginCaller(alice)
	testing.SetRealm(testing.NewCodeRealm("gno.land/r/test/deputy"))
	uassert.AbortsContains(t, cur, "insufficient balance", func() {
		Wrap(cross(cur), "DPC", 1)
	})
	uassert.AbortsContains(t, cur, "insufficient balance", func() {
		Transfer(cross(cur), "DPC", bob, "1")
	})
	uassert.Equal(t, "1000000", BalanceOf("DPC", alice))
}

func TestMintWrapped(cur realm, t *testing.T) {
	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	Register(cross(cur), "Mint Wrapped", "MWT", 18)
	got := MintWrapped(cross(cur), "MWT", alice, "1500000000000000123", "uMWT")
	uassert.Equal(t, int64(1500000), got)
	uassert.Equal(t, int64(1500000), UnitBalanceOf("uMWT", alice))
	uassert.Equal(t, "123", BalanceOf("MWT", alice))
	uassert.Equal(t, int64(0), MintWrapped(cross(cur), "MWT", alice, "5", "uMWT"))
	uassert.True(t, CheckInvariant("MWT"))

	testing.SetRealm(testing.NewUserRealm(bob))
	uassert.AbortsContains(t, cur, "not the minter", func() {
		MintWrapped(cross(cur), "MWT", bob, "1", "MWT")
	})
}

func TestRender(cur realm, t *testing.T) {
	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	Register(cross(cur), "Render *Coin*", "RND", 6)
	Mint(cross(cur), "RND", alice, "2500000")
	testing.SetRealm(testing.NewUserRealm(alice))
	Wrap(cross(cur), "RND", 2)

	home := Render("")
	urequire.True(t, strings.Contains(home, "[RND](/r/moul/denoms/v0:RND): 6 decimals, supply 2500000"))
	page := Render("RND")
	urequire.True(t, strings.Contains(page, "# Render \\*Coin\\* (RND)"), page)
	urequire.True(t, strings.Contains(page, "| RND | 1000000 | 2 |"))
	urequire.True(t, strings.Contains(page, "| mRND | 1000 | not created |"))
	urequire.True(t, strings.Contains(page, "- wrapped: 2000000"))
	uassert.Equal(t, "Unknown denom.", Render("<script>"))
}
