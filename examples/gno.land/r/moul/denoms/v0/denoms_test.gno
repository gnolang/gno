package denoms

import (
	"chain"
	"strconv"
	"strings"
	"testing"

	"gno.land/p/nt/testutils/v0"
	"gno.land/p/nt/uassert/v0"
	"gno.land/p/nt/urequire/v0"
	"gno.land/r/nt/grc20reg/v0"
)

const (
	bridgePath = "gno.land/r/test/bridge"
	evilPath   = "gno.land/r/test/evil"
)

var (
	alice  = testutils.TestAddress("alice")
	bob    = testutils.TestAddress("bob")
	bridge = chain.PackageAddress(bridgePath)
	evil   = chain.PackageAddress(evilPath)
)

func TestRegisterAndMint(cur realm, t *testing.T) {
	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	tag := Register(cross(cur), "wbtc", "Wrapped Bitcoin", "WBTC", 8)
	// No G, M or k units.
	uassert.Equal(t, "WBTC-"+tag+",mWBTC-"+tag+",uWBTC-"+tag, Units(bridge, "wbtc"))

	Mint(cross(cur), "wbtc", alice, "150000000")
	uassert.Equal(t, "150000000", BalanceOf(bridge, "wbtc", alice))
	uassert.Equal(t, "150000000", TotalSupply(bridge, "wbtc"))
	m, id := DenomOf("mWBTC-" + tag)
	uassert.Equal(t, bridge, m)
	uassert.Equal(t, "wbtc", id)

	// Same id twice by the same minter, and bad ids or symbols.
	uassert.AbortsContains(t, cur, "already registered", func() {
		Register(cross(cur), "wbtc", "Again", "WBTC", 8)
	})
	uassert.AbortsContains(t, cur, "invalid denom id", func() {
		Register(cross(cur), "", "Bad", "BAD", 6)
	})
	uassert.AbortsContains(t, cur, "invalid denom id", func() {
		Register(cross(cur), "/leading", "Bad", "BAD", 6)
	})
	uassert.AbortsContains(t, cur, "invalid denom id", func() {
		Register(cross(cur), "a b", "Bad", "BAD", 6)
	})
	uassert.AbortsContains(t, cur, "invalid denom id", func() {
		Register(cross(cur), strings.Repeat("a", MaxIDLen+1), "Bad", "BAD", 6)
	})
	uassert.AbortsContains(t, cur, "invalid symbol", func() {
		Register(cross(cur), "bad", "Bad", "W.BTC", 6)
	})

	// Another minter, user or realm, only reaches its own namespace.
	testing.SetRealm(testing.NewUserRealm(alice))
	uassert.AbortsContains(t, cur, "unknown denom", func() {
		Mint(cross(cur), "wbtc", alice, "1")
	})
	testing.SetRealm(testing.NewCodeRealm(evilPath))
	uassert.AbortsContains(t, cur, "unknown denom", func() {
		Burn(cross(cur), "wbtc", "1")
	})
	uassert.Equal(t, "150000000", TotalSupply(bridge, "wbtc"))
	uassert.True(t, CheckInvariant(bridge, "wbtc"))
}

// TestSquattingDoesNotBlockBridge pins the denom identity fix: a realm that
// registers the bridge's id and symbol first gets its own denom, and the
// bridge registers, mints and wraps as if it were alone.
func TestSquattingDoesNotBlockBridge(cur realm, t *testing.T) {
	const ethID = "transfer/channel-0/0xc02aaa39b223fe8d0a0e5c4f27ead9083c756cc2"
	testing.SetRealm(testing.NewCodeRealm(evilPath))
	evilTag := Register(cross(cur), ethID, "Ether", "ETH", 18)
	Mint(cross(cur), ethID, evil, "1000000000000000000")
	Wrap(cross(cur), "mETH-"+evilTag, 1000)

	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	tag := Register(cross(cur), ethID, "Ether", "ETH", 18)
	urequire.True(t, tag != evilTag)
	got := MintWrapped(cross(cur), ethID, alice, "2000000000000000000", "mETH")
	uassert.Equal(t, int64(2000), got)

	// Distinct unit tokens and registry keys, distinct supplies.
	uassert.Equal(t, int64(2000), UnitBalanceOf("mETH-"+tag, alice))
	uassert.Equal(t, int64(0), UnitBalanceOf("mETH-"+evilTag, alice))
	uassert.Equal(t, "gno.land/r/moul/denoms/v0.mETH-"+tag, UnitTokenKey("mETH-"+tag))
	uassert.Equal(t, "gno.land/r/moul/denoms/v0.mETH-"+evilTag, UnitTokenKey("mETH-"+evilTag))
	uassert.Equal(t, int64(2000), grc20reg.MustGet(UnitTokenKey("mETH-"+tag)).TotalSupply())
	uassert.Equal(t, int64(1000), grc20reg.MustGet(UnitTokenKey("mETH-"+evilTag)).TotalSupply())
	uassert.Equal(t, "2000000000000000000", TotalSupply(bridge, ethID))
	uassert.Equal(t, "1000000000000000000", TotalSupply(evil, ethID))

	// Units of two denoms never convert into each other.
	testing.SetRealm(testing.NewUserRealm(alice))
	uassert.AbortsContains(t, cur, "different denoms", func() {
		Convert(cross(cur), "mETH-"+tag, "uETH-"+evilTag, 1)
	})

	// Render names the minter next to each, so the two are told apart.
	home := Render("")
	urequire.True(t, strings.Contains(home, "`"+ethID+"` by `"+bridgePath+"`"), home)
	urequire.True(t, strings.Contains(home, "`"+ethID+"` by `"+evilPath+"`"), home)
	page := Render(bridge.String() + "/" + ethID)
	urequire.True(t, strings.Contains(page, "- minter: `"+bridgePath+"`"), page)
	urequire.True(t, strings.Contains(page, "| mETH-"+tag+" | 1000000000000000 | 2000 |"), page)
}

func TestICS20IDs(cur realm, t *testing.T) {
	hash := "ibc/27394FB092D2ECCD56123C74F36E4C1F926001CEADA9CA97EA622B25F41E5EB2"
	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	t1 := Register(cross(cur), hash, "USD Coin (channel-1)", "USDC", 6)
	t2 := Register(cross(cur), "transfer/channel-2/uusdc", "USD Coin (channel-2)", "USDC", 6)
	Mint(cross(cur), hash, alice, "5000000")
	Mint(cross(cur), "transfer/channel-2/uusdc", alice, "7000000")
	uassert.Equal(t, "5000000", BalanceOf(bridge, hash, alice))
	uassert.Equal(t, "7000000", BalanceOf(bridge, "transfer/channel-2/uusdc", alice))
	uassert.Equal(t, "USDC-"+t1+",mUSDC-"+t1+",uUSDC-"+t1, Units(bridge, hash))
	uassert.Equal(t, "USDC-"+t2+",mUSDC-"+t2+",uUSDC-"+t2, Units(bridge, "transfer/channel-2/uusdc"))
	page := Render(bridge.String() + "/" + hash)
	urequire.True(t, strings.Contains(page, "- denom id: `"+hash+"`"), page)
	// The longest id is accepted.
	Register(cross(cur), strings.Repeat("x", MaxIDLen), "Long", "LONG", 0)
}

func TestSameSymbolUserMinter(cur realm, t *testing.T) {
	// A user can mint its own "USDC"; Render shows the address, not a path.
	testing.SetRealm(testing.NewUserRealm(bob))
	tag := Register(cross(cur), "usdc", "Bob Dollar", "USDC", 6)
	Mint(cross(cur), "usdc", bob, "1")
	page := Render(bob.String() + "/usdc")
	urequire.True(t, strings.Contains(page, "- minter: `"+bob.String()+"`"), page)
	uassert.Equal(t, "", UnitTokenKey("uUSDC-"+tag))
}

func TestWrapConvertUnwrap(cur realm, t *testing.T) {
	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	tag := Register(cross(cur), "tusd", "Test Dollar", "TUSD", 6)
	Mint(cross(cur), "tusd", alice, "12345678")
	whole, milli, micro := "TUSD-"+tag, "mTUSD-"+tag, "uTUSD-"+tag

	testing.SetRealm(testing.NewUserRealm(alice))
	uassert.Equal(t, "", UnitTokenKey(milli))
	Wrap(cross(cur), milli, 12345)
	uassert.Equal(t, int64(12345), UnitBalanceOf(milli, alice))
	uassert.Equal(t, "678", BalanceOf(bridge, "tusd", alice))
	uassert.Equal(t, "12345000", Locked(bridge, "tusd"))

	// The unit is a plain grc20 in the mainnet registry.
	key := UnitTokenKey(milli)
	uassert.Equal(t, "gno.land/r/moul/denoms/v0."+milli, key)
	tok := grc20reg.MustGet(key)
	uassert.Equal(t, int64(12345), tok.BalanceOf(alice))
	uassert.Equal(t, 0, tok.GetDecimals())
	uassert.Equal(t, "Test Dollar (mTUSD)", tok.GetName())

	out, rem := Convert(cross(cur), milli, whole, 12345)
	uassert.Equal(t, int64(12), out)
	uassert.Equal(t, int64(345), rem)
	uassert.Equal(t, int64(345), UnitBalanceOf(milli, alice))
	uassert.Equal(t, int64(12), UnitBalanceOf(whole, alice))

	q, r := Quote(whole, micro, 2)
	uassert.Equal(t, int64(2000000), q)
	uassert.Equal(t, int64(0), r)

	Unwrap(cross(cur), whole, 2)
	uassert.Equal(t, "2000678", BalanceOf(bridge, "tusd", alice))
	uassert.True(t, CheckInvariant(bridge, "tusd"))

	// Refusals.
	uassert.AbortsContains(t, cur, "below one target unit", func() {
		Convert(cross(cur), milli, whole, 345)
	})
	uassert.AbortsContains(t, cur, "unknown unit token", func() {
		Wrap(cross(cur), "kTUSD-"+tag, 1)
	})
	uassert.AbortsContains(t, cur, "unknown unit token", func() {
		Wrap(cross(cur), "mTUSD", 1)
	})
	uassert.AbortsContains(t, cur, "insufficient balance", func() {
		Wrap(cross(cur), whole, 3)
	})
	uassert.AbortsContains(t, cur, "amount must be positive", func() {
		Wrap(cross(cur), micro, 0)
	})
	uassert.AbortsContains(t, cur, "invalid amount", func() {
		Transfer(cross(cur), bridge, "tusd", bob, "-1")
	})
	uassert.True(t, CheckInvariant(bridge, "tusd"))
}

func TestTransfers(cur realm, t *testing.T) {
	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	tag := Register(cross(cur), "trc", "Transfer Coin", "TRC", 3)
	Mint(cross(cur), "trc", alice, "5000")
	whole := "TRC-" + tag

	testing.SetRealm(testing.NewUserRealm(alice))
	Transfer(cross(cur), bridge, "trc", bob, "1000")
	uassert.Equal(t, "4000", BalanceOf(bridge, "trc", alice))
	uassert.Equal(t, "1000", BalanceOf(bridge, "trc", bob))

	Wrap(cross(cur), whole, 3)
	TransferUnit(cross(cur), whole, bob, 1)
	uassert.Equal(t, int64(1), UnitBalanceOf(whole, bob))

	// A DEX pool realm spends an allowance through grc20reg.
	pool := chain.PackageAddress("gno.land/r/test/pool")
	ApproveUnit(cross(cur), whole, pool, 2)
	testing.SetRealm(testing.NewCodeRealm("gno.land/r/test/pool"))
	grc20reg.TransferFrom(0, cur, UnitTokenKey(whole), alice, pool, 2)
	uassert.Equal(t, int64(2), UnitBalanceOf(whole, pool))
	uassert.Equal(t, int64(0), UnitBalanceOf(whole, alice))

	uassert.AbortsContains(t, cur, "not attached", func() {
		TransferUnit(cross(cur), "mTRC-"+tag, bob, 1)
	})
	uassert.True(t, CheckInvariant(bridge, "trc"))
}

// TestBurnOwnBalanceOnly pins the burn scope: the minter burns only what it
// holds, never a user's balance, and the return path is unwrap, transfer or
// allowance, then burn.
func TestBurnOwnBalanceOnly(cur realm, t *testing.T) {
	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	tag := Register(cross(cur), "brn", "Burn Coin", "BRN", 6)
	MintWrapped(cross(cur), "brn", alice, "3000000", "BRN")
	whole := "BRN-" + tag

	// The bridge holds nothing: burning refuses, alice is untouched.
	uassert.AbortsContains(t, cur, "insufficient balance", func() {
		Burn(cross(cur), "brn", "1000000")
	})
	uassert.Equal(t, int64(3), UnitBalanceOf(whole, alice))

	// Path 1: alice unwraps and transfers uint256 to the bridge.
	testing.SetRealm(testing.NewUserRealm(alice))
	Unwrap(cross(cur), whole, 1)
	Transfer(cross(cur), bridge, "brn", bridge, "1000000")

	// Path 2: alice approves the bridge on the unit; it pulls and unwraps.
	ApproveUnit(cross(cur), whole, bridge, 1)
	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	grc20reg.TransferFrom(0, cur, UnitTokenKey(whole), alice, bridge, 1)
	Unwrap(cross(cur), whole, 1)

	Burn(cross(cur), "brn", "2000000")
	uassert.Equal(t, "1000000", TotalSupply(bridge, "brn"))
	uassert.Equal(t, "0", BalanceOf(bridge, "brn", bridge))
	uassert.Equal(t, int64(1), UnitBalanceOf(whole, alice))
	uassert.True(t, CheckInvariant(bridge, "brn"))
}

// TestIntermediateRealmActsAsItself pins that a realm calling in on behalf of
// a signing user spends its own balance, never the user's.
func TestIntermediateRealmActsAsItself(cur realm, t *testing.T) {
	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	tag := Register(cross(cur), "dpc", "Deputy Coin", "DPC", 6)
	Mint(cross(cur), "dpc", alice, "1000000")

	testing.SetOriginCaller(alice)
	testing.SetRealm(testing.NewCodeRealm("gno.land/r/test/deputy"))
	uassert.AbortsContains(t, cur, "insufficient balance", func() {
		Wrap(cross(cur), "DPC-"+tag, 1)
	})
	uassert.AbortsContains(t, cur, "insufficient balance", func() {
		Transfer(cross(cur), bridge, "dpc", bob, "1")
	})
	uassert.Equal(t, "1000000", BalanceOf(bridge, "dpc", alice))
}

func TestMintWrapped(cur realm, t *testing.T) {
	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	tag := Register(cross(cur), "mwt", "Mint Wrapped", "MWT", 18)
	micro := "uMWT-" + tag
	got := MintWrapped(cross(cur), "mwt", alice, "1500000000000000123", "uMWT")
	uassert.Equal(t, int64(1500000), got)
	uassert.Equal(t, int64(1500000), UnitBalanceOf(micro, alice))
	uassert.Equal(t, "123", BalanceOf(bridge, "mwt", alice))
	uassert.Equal(t, int64(0), MintWrapped(cross(cur), "mwt", alice, "5", "uMWT"))
	uassert.True(t, CheckInvariant(bridge, "mwt"))
	uassert.AbortsContains(t, cur, "unknown unit", func() {
		MintWrapped(cross(cur), "mwt", alice, "1", "kMWT")
	})

	testing.SetRealm(testing.NewUserRealm(bob))
	uassert.AbortsContains(t, cur, "unknown denom", func() {
		MintWrapped(cross(cur), "mwt", bob, "1", "MWT")
	})
}

// TestMintWrappedOverflowFallsBack pins that a receive never fails on the
// unit's int64 cap: the amount lands in uint256 instead.
func TestMintWrappedOverflowFallsBack(cur realm, t *testing.T) {
	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	tag := Register(cross(cur), "ovf", "Overflow", "OVF", 18)
	atto := "aOVF-" + tag
	max := strconv.FormatInt(maxInt64, 10)
	uassert.Equal(t, maxInt64, MintWrapped(cross(cur), "ovf", alice, max, "aOVF"))

	// One more aOVF would overflow the unit supply: credited as uint256.
	uassert.Equal(t, int64(0), MintWrapped(cross(cur), "ovf", bob, "1000", "aOVF"))
	uassert.Equal(t, "1000", BalanceOf(bridge, "ovf", bob))
	uassert.Equal(t, int64(0), UnitBalanceOf(atto, bob))

	// More than an int64 of units in one receive: also uint256.
	huge := "100000000000000000000000000000000000000" // 1e38 wei
	uassert.Equal(t, int64(0), MintWrapped(cross(cur), "ovf", bob, huge, "uOVF"))
	uassert.Equal(t, "100000000000000000000000000000000001000", BalanceOf(bridge, "ovf", bob))
	uassert.True(t, CheckInvariant(bridge, "ovf"))
}

func TestRender(cur realm, t *testing.T) {
	testing.SetRealm(testing.NewCodeRealm(bridgePath))
	tag := Register(cross(cur), "rnd", "Render *Coin*", "RND", 6)
	Mint(cross(cur), "rnd", alice, "2500000")
	testing.SetRealm(testing.NewUserRealm(alice))
	whole := "RND-" + tag
	Wrap(cross(cur), whole, 2)

	page := Render(bridge.String() + "/rnd")
	urequire.True(t, strings.Contains(page, "# Render \\*Coin\\* (RND)"), page)
	urequire.True(t, strings.Contains(page, "| "+whole+" | 1000000 | 2 |"), page)
	urequire.True(t, strings.Contains(page, "not created |"), page)
	urequire.True(t, strings.Contains(page, "- wrapped: 2000000"), page)
	uassert.Equal(t, "Unknown denom.", Render("<script>"))
	uassert.Equal(t, "Unknown denom.", Render("<script>/rnd"))
	uassert.Equal(t, "Unknown denom.", Render(bob.String()+"/rnd"))
}

func TestRenderPaging(cur realm, t *testing.T) {
	testing.SetRealm(testing.NewCodeRealm("gno.land/r/test/pager"))
	for i := denoms.Size(); i < 2*PageSize+1; i++ {
		Register(cross(cur), "p"+strconv.Itoa(i), "Paged", "PG", 0)
	}
	total := denoms.Size()
	pages := (total + PageSize - 1) / PageSize
	urequire.True(t, pages >= 3)

	first := Render("")
	uassert.Equal(t, PageSize, strings.Count(first, "\n- ["), first)
	urequire.True(t, strings.Contains(first, "Page 1 of "+strconv.Itoa(pages)), first)
	urequire.True(t, strings.Contains(first, "[next](/r/moul/denoms/v0:?page=2)"), first)
	urequire.False(t, strings.Contains(first, "[previous]"), first)

	mid := Render("?page=2")
	uassert.Equal(t, PageSize, strings.Count(mid, "\n- ["), mid)
	urequire.True(t, strings.Contains(mid, "[previous](/r/moul/denoms/v0:?page=1)"), mid)
	urequire.True(t, strings.Contains(mid, "[next](/r/moul/denoms/v0:?page=3)"), mid)

	last := Render("?page=" + strconv.Itoa(pages))
	urequire.False(t, strings.Contains(last, "[next]"), last)
	uassert.Equal(t, total-(pages-1)*PageSize, strings.Count(last, "\n- ["), last)

	uassert.Equal(t, "Unknown page.", Render("?page=0"))
	uassert.Equal(t, "Unknown page.", Render("?page="+strconv.Itoa(pages+1)))
	uassert.Equal(t, "Unknown page.", Render("?page=x"))
}
