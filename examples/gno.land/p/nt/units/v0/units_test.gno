package units

import (
	"math"
	"strings"
	"testing"

	u256 "gno.land/p/gnoswap/uint256/v1"
	"gno.land/p/nt/grc20/v0"
	"gno.land/p/nt/testutils/v0"
	"gno.land/p/nt/uassert/v0"
	"gno.land/p/nt/urequire/v0"
)

var (
	alice = testutils.TestAddress("alice")
	bob   = testutils.TestAddress("bob")
)

func n(s string) *u256.Uint { return u256.MustFromDecimal(s) }

// newFamily builds a family and creates every unit token, as an owner realm
// would.
func newFamily(cur realm, t *testing.T, name, symbol string, decimals int, tag string) *Family {
	testing.SetRealm(testing.NewCodeRealm("gno.land/r/test/units_" + strings.ToLower(symbol)))
	f, err := NewFamily(name, symbol, decimals, tag)
	urequire.NoError(t, err)
	for _, u := range f.Units() {
		_, created, err := f.Ensure(u.Symbol(), cur)
		urequire.NoError(t, err)
		urequire.True(t, created)
	}
	return f
}

func symbols(f *Family, token bool) string {
	var out []string
	for _, u := range f.Units() {
		if token {
			out = append(out, u.TokenSymbol())
		} else {
			out = append(out, u.Symbol())
		}
	}
	return strings.Join(out, " ")
}

func TestDerive(t *testing.T) {
	f, err := NewFamily("Ether", "ETH", 18, "")
	urequire.NoError(t, err)
	// No G, M or k: the whole unit and the SI submultiples only.
	uassert.Equal(t, "ETH mETH uETH nETH pETH fETH aETH", symbols(f, false))
	m, _ := f.Unit("mETH")
	uassert.Equal(t, "1000000000000000", m.Factor().Dec())
	whole, _ := f.Unit("ETH")
	uassert.Equal(t, "1000000000000000000", whole.Factor().Dec())
	for _, big := range []string{"GETH", "METH", "kETH"} {
		_, err = f.Unit(big)
		uassert.ErrorIs(t, err, ErrUnknownUnit, big)
	}

	// BTC has 8 decimals: the finest whole SI step is uBTC (100 sat).
	b, _ := NewFamily("Bitcoin", "BTC", 8, "")
	uassert.Equal(t, "BTC mBTC uBTC", symbols(b, false))
	usd, _ := NewFamily("Dollar", "USD", 2, "")
	uassert.Equal(t, "USD", symbols(usd, false))

	// A tag makes the token symbols distinct, display symbols unchanged.
	tagged, err := NewFamily("Ether", "ETH", 18, "1f")
	urequire.NoError(t, err)
	uassert.Equal(t, "ETH-1f mETH-1f uETH-1f nETH-1f pETH-1f fETH-1f aETH-1f", symbols(tagged, true))
	uassert.Equal(t, "ETH mETH uETH nETH pETH fETH aETH", symbols(tagged, false))

	_, err = NewFamily("Bad", "ETH", 31, "")
	uassert.ErrorIs(t, err, ErrInvalidDecimals)
	_, err = NewFamily("Bad", "ETH", -1, "")
	uassert.ErrorIs(t, err, ErrInvalidDecimals)
	_, err = NewFamily("Bad", "E.TH", 6, "")
	uassert.ErrorIs(t, err, ErrInvalidSymbol)
	_, err = NewFamily("Bad", "ABCDEFGHIJK", 6, "")
	uassert.ErrorIs(t, err, ErrInvalidSymbol)
	_, err = NewFamily("Bad", "ETH", 6, "a-b")
	uassert.ErrorIs(t, err, ErrInvalidTag)
	// mWSTETH-zzzz is 12 characters, past grc20's 11.
	_, err = NewFamily("Bad", "WSTETH", 18, "zzzz")
	uassert.ErrorIs(t, err, ErrSymbolTooLong)
	_, err = NewFamily("", "ETH", 6, "")
	uassert.ErrorIs(t, err, ErrInvalidName)
}

func TestWrapUnwrap(cur realm, t *testing.T) {
	f := newFamily(cur, t, "Ether", "ETH", 18, "")
	urequire.NoError(t, f.Mint(alice, n("1500000000000000000")))

	urequire.NoError(t, f.Wrap(alice, "mETH", 1000))
	m, _ := f.Unit("mETH")
	uassert.Equal(t, int64(1000), m.Token().BalanceOf(alice))
	uassert.Equal(t, "500000000000000000", f.BalanceOf(alice).Dec())
	uassert.Equal(t, "1000000000000000000", f.Locked().Dec())

	urequire.NoError(t, f.Wrap(alice, "uETH", 500000))
	uassert.Equal(t, "0", f.BalanceOf(alice).Dec())
	uassert.True(t, f.CheckInvariant())

	// Not enough base left.
	uassert.ErrorIs(t, f.Wrap(alice, "aETH", 1), errInsufficient())

	urequire.NoError(t, f.Unwrap(alice, "mETH", 250))
	uassert.Equal(t, int64(750), m.Token().BalanceOf(alice))
	uassert.Equal(t, "250000000000000000", f.BalanceOf(alice).Dec())
	uassert.True(t, f.CheckInvariant())

	// Unwrapping more than held is refused and changes nothing.
	uassert.ErrorIs(t, f.Unwrap(bob, "mETH", 1), grc20.ErrInsufficientBalance)
	uassert.True(t, f.CheckInvariant())

	// Unit token moves go through the family, never a leaked ledger.
	urequire.NoError(t, f.TransferUnit("mETH", alice, bob, 50))
	uassert.Equal(t, int64(50), m.Token().BalanceOf(bob))
	urequire.NoError(t, f.ApproveUnit("mETH", alice, bob, 7))
	uassert.Equal(t, int64(7), m.Token().Allowance(alice, bob))
	uassert.ErrorIs(t, f.TransferUnit("xETH", alice, bob, 1), ErrUnknownUnit)
}

func errInsufficient() error {
	// u256ledger.ErrInsufficientBalance, reached through the family.
	f, _ := NewFamily("x", "X", 0, "")
	return f.Burn(alice, u256.One())
}

func TestConvert(cur realm, t *testing.T) {
	f := newFamily(cur, t, "Ether", "ETH", 18, "")
	urequire.NoError(t, f.Mint(alice, n("2000000000000000000")))
	urequire.NoError(t, f.Wrap(alice, "uETH", 1234567))

	// Coarser: floor, remainder stays in uETH.
	out, rem, err := f.Convert(alice, "uETH", "mETH", 1234567)
	urequire.NoError(t, err)
	uassert.Equal(t, int64(1234), out)
	uassert.Equal(t, int64(567), rem)
	u, _ := f.Unit("uETH")
	m, _ := f.Unit("mETH")
	uassert.Equal(t, int64(567), u.Token().BalanceOf(alice))
	uassert.Equal(t, int64(1234), m.Token().BalanceOf(alice))
	uassert.True(t, f.CheckInvariant())

	// Finer: exact.
	out, rem, err = f.Convert(alice, "mETH", "nETH", 1000)
	urequire.NoError(t, err)
	uassert.Equal(t, int64(1000000000), out)
	uassert.Equal(t, int64(0), rem)
	uassert.True(t, f.CheckInvariant())

	// Below one target unit is refused.
	_, _, err = f.Convert(alice, "uETH", "mETH", 567)
	uassert.ErrorIs(t, err, ErrBelowUnit)
	_, _, err = f.Convert(alice, "aETH", "ETH", 1)
	uassert.ErrorIs(t, err, ErrBelowUnit)
	// Same unit, unknown unit, bad amount.
	_, _, err = f.Convert(alice, "mETH", "mETH", 1)
	uassert.ErrorIs(t, err, ErrSameUnit)
	_, _, err = f.Convert(alice, "mETH", "xETH", 1)
	uassert.ErrorIs(t, err, ErrUnknownUnit)
	_, _, err = f.Convert(alice, "mETH", "uETH", 0)
	uassert.ErrorIs(t, err, ErrInvalidAmount)
	// Not held.
	_, _, err = f.Convert(bob, "mETH", "uETH", 1)
	uassert.ErrorIs(t, err, grc20.ErrInsufficientBalance)

	q, r, err := f.Quote("uETH", "ETH", 2500000)
	urequire.NoError(t, err)
	uassert.Equal(t, int64(2), q)
	uassert.Equal(t, int64(500000), r)

	// Exponent gap beyond int64 range, on a 30-decimal family.
	g := newFamily(cur, t, "Wide", "W", 30, "")
	_, _, err = g.Quote("qW", "W", 1)
	uassert.ErrorIs(t, err, ErrBelowUnit)
	_, _, err = g.Quote("W", "qW", 1)
	uassert.ErrorIs(t, err, ErrSupplyOverflow)
}

func TestSupplyOverflow(cur realm, t *testing.T) {
	f := newFamily(cur, t, "Ether", "ETH", 18, "")
	// 1e11 ETH: enough base for more than MaxInt64 aETH.
	urequire.NoError(t, f.Mint(alice, n("100000000000000000000000000000")))
	urequire.NoError(t, f.Wrap(alice, "aETH", math.MaxInt64))
	uassert.False(t, f.CanWrap("aETH", 1))
	uassert.True(t, f.CanWrap("ETH", 1))
	uassert.ErrorIs(t, f.Wrap(alice, "aETH", 1), ErrSupplyOverflow)
	urequire.NoError(t, f.Wrap(alice, "ETH", 1000))
	_, _, err := f.Convert(alice, "ETH", "aETH", 1)
	uassert.ErrorIs(t, err, ErrSupplyOverflow)
	uassert.True(t, f.CheckInvariant())

	// amount x factor always fits uint256 with int64 amounts and D <= 30.
	w := newFamily(cur, t, "Wide", "W", 30, "")
	whole, _ := w.Unit("W")
	v, err := whole.BaseValue(math.MaxInt64)
	urequire.NoError(t, err)
	uassert.Equal(t, "9223372036854775807000000000000000000000000000000", v.Dec())
	_, err = whole.BaseValue(-1)
	uassert.ErrorIs(t, err, ErrInvalidAmount)
}

func TestNotCreated(t *testing.T) {
	f, _ := NewFamily("Ether", "ETH", 18, "")
	uassert.ErrorIs(t, f.Wrap(alice, "mETH", 1), ErrNotCreated)
	uassert.ErrorIs(t, f.Wrap(alice, "zETH", 1), ErrUnknownUnit)
	uassert.ErrorIs(t, f.TransferUnit("mETH", alice, bob, 1), ErrNotCreated)
	uassert.True(t, f.CanWrap("mETH", math.MaxInt64))
	uassert.Equal(t, int64(0), f.Units()[1].Supply())
}

func TestEnsure(cur realm, t *testing.T) {
	testing.SetRealm(testing.NewCodeRealm("gno.land/r/test/bridge"))
	f, _ := NewFamily("Ether", "ETH", 18, "")
	tok, created, err := f.Ensure("mETH", cur)
	urequire.NoError(t, err)
	uassert.True(t, created)
	uassert.Equal(t, "mETH", tok.GetSymbol())
	uassert.Equal(t, "Ether (mETH)", tok.GetName())
	uassert.Equal(t, 0, tok.GetDecimals())
	uassert.True(t, strings.HasPrefix(tok.ID(), "gno.land/r/test/bridge.mETH."), tok.ID())
	m, _ := f.Unit("mETH")
	uassert.True(t, m.Token() == tok)

	// Idempotent: the same token, not created again.
	again, created, err := f.Ensure("mETH", cur)
	urequire.NoError(t, err)
	uassert.False(t, created)
	uassert.True(t, again == tok)
	_, _, err = f.Ensure("METH", cur)
	uassert.ErrorIs(t, err, ErrUnknownUnit)

	// A tag ends every token symbol, display symbols unchanged.
	g, _ := NewFamily("USD Coin", "USDC", 6, "b")
	tagged, _, _ := g.Ensure("uUSDC", cur)
	uassert.Equal(t, "uUSDC-b", tagged.GetSymbol())
	uassert.Equal(t, "USD Coin (uUSDC)", tagged.GetName())
}

func TestMintWrapped(cur realm, t *testing.T) {
	f := newFamily(cur, t, "Ether", "ETH", 18, "")
	u, _ := f.Unit("uETH")

	// 0.25 ETH plus 7 wei of dust: the dust stays in uint256.
	n1, fb, err := f.MintWrapped(alice, n("250000000000000007"), "uETH")
	urequire.NoError(t, err)
	uassert.Equal(t, int64(250000), n1)
	uassert.False(t, fb)
	uassert.Equal(t, int64(250000), u.Token().BalanceOf(alice))
	uassert.Equal(t, "7", f.BalanceOf(alice).Dec())

	// Below one unit: nothing wrapped, no fallback.
	n2, fb, err := f.MintWrapped(bob, n("5"), "uETH")
	urequire.NoError(t, err)
	uassert.Equal(t, int64(0), n2)
	uassert.False(t, fb)
	uassert.Equal(t, "5", f.BalanceOf(bob).Dec())

	// Past the int64 cap of aETH: everything stays uint256, fallback set.
	n3, fb, err := f.MintWrapped(bob, n("10000000000000000000"), "aETH")
	urequire.NoError(t, err)
	uassert.Equal(t, int64(0), n3)
	uassert.True(t, fb)
	uassert.Equal(t, "10000000000000000005", f.BalanceOf(bob).Dec())
	uassert.True(t, f.CheckInvariant())

	// The receive needs a created unit token once something wraps.
	g, _ := NewFamily("Ether", "ETH", 18, "")
	_, _, err = g.MintWrapped(alice, n("1000000000000"), "uETH")
	uassert.ErrorIs(t, err, ErrNotCreated)
	uassert.Equal(t, "0", g.TotalSupply().Dec(), "refused before minting")
	_, _, err = g.MintWrapped(alice, n("1"), "xETH")
	uassert.ErrorIs(t, err, ErrUnknownUnit)
}

// TestInvariantRandomSequence drives a deterministic pseudo-random sequence
// of mint, burn, transfer, wrap, unwrap and convert, and checks after every
// step that the units are exactly backed.
func TestInvariantRandomSequence(cur realm, t *testing.T) {
	f := newFamily(cur, t, "Ether", "ETH", 18, "")
	users := []address{alice, bob, testutils.TestAddress("carol")}
	units := f.Units()
	seed := uint64(42)
	next := func(m uint64) uint64 {
		seed = seed*6364136223846793005 + 1442695040888963407
		return (seed >> 33) % m
	}
	ok := 0
	for i := 0; i < 300; i++ {
		who := users[next(3)]
		u := units[next(uint64(len(units)))]
		amt := int64(1 + next(100000))
		var err error
		switch next(6) {
		case 0:
			err = f.Mint(who, n("1000000000000000000"))
		case 1:
			err = f.Burn(who, u256.NewUint(uint64(amt)*1000000))
		case 2:
			err = f.Transfer(who, users[next(3)], u256.NewUint(uint64(amt)))
		case 3:
			err = f.Wrap(who, u.Symbol(), amt)
		case 4:
			err = f.Unwrap(who, u.Symbol(), amt)
		case 5:
			v := units[next(uint64(len(units)))]
			_, _, err = f.Convert(who, u.Symbol(), v.Symbol(), amt)
		}
		if err == nil {
			ok++
		}
		if !f.CheckInvariant() {
			t.Fatalf("invariant broken at step %d", i)
		}
	}
	uassert.True(t, ok > 50, "too few successful steps")
}
