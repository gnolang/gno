package u256ledger

import (
	"testing"

	u256 "gno.land/p/gnoswap/uint256/v1"
	"gno.land/p/nt/testutils/v0"
	"gno.land/p/nt/uassert/v0"
)

var (
	alice = testutils.TestAddress("alice")
	bob   = testutils.TestAddress("bob")
)

func n(s string) *u256.Uint { return u256.MustFromDecimal(s) }

func checkInvariant(t *testing.T, l *Ledger) {
	t.Helper()
	got := new(u256.Uint).Add(l.SumBalances(), l.Locked())
	uassert.Equal(t, l.TotalSupply().Dec(), got.Dec())
}

func TestMintBurnTransfer(t *testing.T) {
	l := New()
	uassert.NoError(t, l.Mint(alice, n("1500000000000000000")))
	uassert.Equal(t, "1500000000000000000", l.BalanceOf(alice).Dec())
	uassert.NoError(t, l.Transfer(alice, bob, n("500000000000000000")))
	uassert.Equal(t, "1000000000000000000", l.BalanceOf(alice).Dec())
	uassert.Equal(t, "500000000000000000", l.BalanceOf(bob).Dec())
	uassert.NoError(t, l.Burn(bob, n("500000000000000000")))
	uassert.Equal(t, "0", l.BalanceOf(bob).Dec())
	uassert.Equal(t, 1, l.Accounts())
	uassert.Equal(t, "1000000000000000000", l.TotalSupply().Dec())
	checkInvariant(t, l)
}

func TestLockUnlock(t *testing.T) {
	l := New()
	uassert.NoError(t, l.Mint(alice, n("100")))
	uassert.NoError(t, l.Lock(alice, n("60")))
	uassert.Equal(t, "40", l.BalanceOf(alice).Dec())
	uassert.Equal(t, "60", l.Locked().Dec())
	checkInvariant(t, l)
	uassert.NoError(t, l.Unlock(bob, n("10")))
	uassert.Equal(t, "10", l.BalanceOf(bob).Dec())
	uassert.ErrorIs(t, l.Unlock(bob, n("51")), ErrInsufficientLocked)
	uassert.ErrorIs(t, l.Lock(alice, n("41")), ErrInsufficientBalance)
	checkInvariant(t, l)
}

func TestRefusals(t *testing.T) {
	l := New()
	max := new(u256.Uint).SetAllOne()
	uassert.NoError(t, l.Mint(alice, max))
	uassert.ErrorIs(t, l.Mint(bob, n("1")), ErrOverflow)
	uassert.Equal(t, "0", l.BalanceOf(bob).Dec())
	uassert.ErrorIs(t, l.Burn(bob, n("1")), ErrInsufficientBalance)
	uassert.ErrorIs(t, l.Transfer(bob, alice, n("1")), ErrInsufficientBalance)
	uassert.ErrorIs(t, l.Transfer(alice, alice, n("1")), ErrSelfTransfer)
	uassert.ErrorIs(t, l.Mint(alice, u256.Zero()), ErrInvalidAmount)
	uassert.ErrorIs(t, l.Mint(alice, nil), ErrInvalidAmount)
	uassert.ErrorIs(t, l.Mint(address(""), n("1")), ErrInvalidAddress)
	uassert.ErrorIs(t, l.Transfer(alice, address("bad"), n("1")), ErrInvalidAddress)
	checkInvariant(t, l)
}

func TestReturnedValuesAreCopies(t *testing.T) {
	l := New()
	uassert.NoError(t, l.Mint(alice, n("7")))
	b := l.BalanceOf(alice)
	b.SetUint64(1000)
	m := l.Minted()
	m.SetUint64(1000)
	uassert.Equal(t, "7", l.BalanceOf(alice).Dec())
	uassert.Equal(t, "7", l.Minted().Dec())
}
