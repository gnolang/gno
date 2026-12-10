package units

import (
	"math"
	"strings"
	"testing"

	"gno.land/p/nt/grc20/v0"
	"gno.land/p/nt/testutils/v0"
	"gno.land/p/nt/uassert/v0"
	"gno.land/p/nt/urequire/v0"
	u256 "gno.land/p/onbloc/uint256/v0"
)

var (
	alice = testutils.TestAddress("alice")
	bob   = testutils.TestAddress("bob")
)

func n(s string) *u256.Uint { return u256.MustFromDecimal(s) }

// newFamily builds a family and attaches every unit token, created from a
// test code realm as the registry realm would.
func newFamily(cur realm, t *testing.T, name, symbol string, decimals int) *Family {
	testing.SetRealm(testing.NewCodeRealm("gno.land/r/test/units_" + strings.ToLower(symbol)))
	f, err := NewFamily(name, symbol, decimals)
	urequire.NoError(t, err)
	for _, u := range f.Units() {
		tok, led := grc20.NewToken(f.UnitName(u), u.Symbol(), 0, 0, cur)
		urequire.NoError(t, f.Attach(u.Symbol(), tok, led))
	}
	return f
}

func TestDerive(t *testing.T) {
	f, err := NewFamily("Ether", "ETH", 18)
	urequire.NoError(t, err)
	var syms []string
	for _, u := range f.Units() {
		syms = append(syms, u.Symbol())
	}
	uassert.Equal(t, "GETH METH kETH ETH mETH uETH nETH pETH fETH aETH", strings.Join(syms, " "))
	m, _ := f.Unit("mETH")
	uassert.Equal(t, "1000000000000000", m.Factor().Dec())
	g, _ := f.Unit("GETH")
	uassert.Equal(t, "1000000000000000000000000000", g.Factor().Dec())

	// BTC has 8 decimals: the finest whole SI step is uBTC (100 sat).
	uassert.Equal(t, "GBTC MBTC kBTC BTC mBTC uBTC", strings.Join(UnitSymbols("BTC", 8), " "))
	uassert.Equal(t, "GUSD MUSD kUSD USD", strings.Join(UnitSymbols("USD", 2), " "))

	_, err = NewFamily("Bad", "ETH", 31)
	uassert.ErrorIs(t, err, ErrInvalidDecimals)
	_, err = NewFamily("Bad", "ETH", -1)
	uassert.ErrorIs(t, err, ErrInvalidDecimals)
	_, err = NewFamily("Bad", "E.TH", 6)
	uassert.ErrorIs(t, err, ErrInvalidSymbol)
	_, err = NewFamily("Bad", "ABCDEFGHIJK", 6)
	uassert.ErrorIs(t, err, ErrInvalidSymbol)
	_, err = NewFamily("", "ETH", 6)
	uassert.ErrorIs(t, err, ErrInvalidName)
}

func TestWrapUnwrap(cur realm, t *testing.T) {
	f := newFamily(cur, t, "Ether", "ETH", 18)
	urequire.NoError(t, f.Base().Mint(alice, n("1500000000000000000")))

	urequire.NoError(t, f.Wrap(alice, "mETH", 1000))
	m, _ := f.Unit("mETH")
	uassert.Equal(t, int64(1000), m.Token().BalanceOf(alice))
	uassert.Equal(t, "500000000000000000", f.Base().BalanceOf(alice).Dec())
	uassert.Equal(t, "1000000000000000000", f.Base().Locked().Dec())

	urequire.NoError(t, f.Wrap(alice, "uETH", 500000))
	uassert.Equal(t, "0", f.Base().BalanceOf(alice).Dec())
	uassert.True(t, f.CheckInvariant())

	// Not enough base left.
	uassert.ErrorIs(t, f.Wrap(alice, "aETH", 1), errInsufficient())

	urequire.NoError(t, f.Unwrap(alice, "mETH", 250))
	uassert.Equal(t, int64(750), m.Token().BalanceOf(alice))
	uassert.Equal(t, "250000000000000000", f.Base().BalanceOf(alice).Dec())
	uassert.True(t, f.CheckInvariant())

	// Unwrapping more than held is refused and changes nothing.
	uassert.ErrorIs(t, f.Unwrap(bob, "mETH", 1), grc20.ErrInsufficientBalance)
	uassert.True(t, f.CheckInvariant())
}

func errInsufficient() error {
	// u256ledger.ErrInsufficientBalance, reached through the family.
	f, _ := NewFamily("x", "X", 0)
	return f.Base().Burn(alice, u256.One())
}

func TestConvert(cur realm, t *testing.T) {
	f := newFamily(cur, t, "Ether", "ETH", 18)
	urequire.NoError(t, f.Base().Mint(alice, n("2000000000000000000")))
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
	// Exponent gap beyond int64 range.
	_, _, err = f.Convert(alice, "aETH", "GETH", 1)
	uassert.ErrorIs(t, err, ErrBelowUnit)
	_, _, err = f.Convert(alice, "GETH", "aETH", 1)
	uassert.ErrorIs(t, err, ErrSupplyOverflow)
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
}

func TestSupplyOverflow(cur realm, t *testing.T) {
	f := newFamily(cur, t, "Ether", "ETH", 18)
	// 1e9 ETH: enough base for more than MaxInt64 aETH.
	urequire.NoError(t, f.Base().Mint(alice, n("100000000000000000000000000000")))
	urequire.NoError(t, f.Wrap(alice, "aETH", math.MaxInt64))
	uassert.ErrorIs(t, f.Wrap(alice, "aETH", 1), ErrSupplyOverflow)
	urequire.NoError(t, f.Wrap(alice, "ETH", 1000))
	_, _, err := f.Convert(alice, "ETH", "aETH", 1)
	uassert.ErrorIs(t, err, ErrSupplyOverflow)
	uassert.True(t, f.CheckInvariant())

	// uint256 overflow of amount x factor cannot happen with int64 amounts
	// and D <= 30, so BaseValue only refuses non-positive amounts.
	g, _ := f.Unit("GETH")
	_, err = g.BaseValue(math.MaxInt64)
	uassert.NoError(t, err)
	_, err = g.BaseValue(-1)
	uassert.ErrorIs(t, err, ErrInvalidAmount)
}

func TestNotAttached(t *testing.T) {
	f, _ := NewFamily("Ether", "ETH", 18)
	uassert.ErrorIs(t, f.Wrap(alice, "mETH", 1), ErrNotAttached)
	uassert.ErrorIs(t, f.Wrap(alice, "zETH", 1), ErrUnknownUnit)
	uassert.ErrorIs(t, f.Attach("mETH", nil, nil), ErrTokenMismatch)
}

func TestAttachRefusals(cur realm, t *testing.T) {
	f := newFamily(cur, t, "Ether", "ETH", 18)
	tok, led := grc20.NewToken("x", "mETH", 0, 1, cur)
	uassert.ErrorIs(t, f.Attach("mETH", tok, led), ErrAlreadyAttached)

	g, _ := NewFamily("Ether", "ETH", 18)
	wrongDec, wl := grc20.NewToken("x", "mETH", 6, 2, cur)
	uassert.ErrorIs(t, g.Attach("mETH", wrongDec, wl), ErrTokenMismatch)
	wrongSym, sl := grc20.NewToken("x", "uETH", 0, 3, cur)
	uassert.ErrorIs(t, g.Attach("mETH", wrongSym, sl), ErrTokenMismatch)
}

// TestInvariantRandomSequence drives a deterministic pseudo-random sequence
// of mint, burn, transfer, wrap, unwrap and convert, and checks after every
// step that the units are exactly backed.
func TestInvariantRandomSequence(cur realm, t *testing.T) {
	f := newFamily(cur, t, "Ether", "ETH", 18)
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
		u := units[3+next(uint64(len(units)-3))] // ETH .. aETH
		amt := int64(1 + next(100000))
		var err error
		switch next(6) {
		case 0:
			err = f.Base().Mint(who, n("1000000000000000000"))
		case 1:
			err = f.Base().Burn(who, u256.NewUint(uint64(amt)*1000000))
		case 2:
			err = f.Base().Transfer(who, users[next(3)], u256.NewUint(uint64(amt)))
		case 3:
			err = f.Wrap(who, u.Symbol(), amt)
		case 4:
			err = f.Unwrap(who, u.Symbol(), amt)
		case 5:
			v := units[3+next(uint64(len(units)-3))]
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
