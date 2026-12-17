// Package u256ledger is a uint256 balance ledger for one denom.
//
// It keeps per-address balances, the total minted and burned, and a locked
// amount: value moved out of balances into an escrow that some other
// representation (for example the int64 unit tokens of p/nt/units) stands
// for. Every mutation refuses overflow and underflow instead of wrapping.
//
// The ledger holds no authority model of its own. Its mutating methods are
// meant to be called only by the realm that stores it; that realm decides who
// may mint, burn or move. Never hand a *Ledger out of a realm.
//
// Arithmetic uses gno.land/p/gnoswap/uint256/v1. Add and Sub there wrap
// modulo 2^256, so every Add that could overflow goes through AddOverflow and
// every Sub is preceded by an Lt check.
package u256ledger

import (
	"errors"

	u256 "gno.land/p/gnoswap/uint256/v1"
	"gno.land/p/nt/avl/v0"
)

var (
	ErrInvalidAddress      = errors.New("u256ledger: invalid address")
	ErrInvalidAmount       = errors.New("u256ledger: amount must be positive")
	ErrInsufficientBalance = errors.New("u256ledger: insufficient balance")
	ErrInsufficientLocked  = errors.New("u256ledger: insufficient locked amount")
	ErrOverflow            = errors.New("u256ledger: uint256 overflow")
	ErrSelfTransfer        = errors.New("u256ledger: cannot transfer to self")
)

// Ledger is the uint256 state of one denom.
type Ledger struct {
	balances avl.Tree // address string -> *u256.Uint
	minted   *u256.Uint
	burned   *u256.Uint
	locked   *u256.Uint
}

// New returns an empty ledger.
func New() *Ledger {
	return &Ledger{minted: u256.Zero(), burned: u256.Zero(), locked: u256.Zero()}
}

// BalanceOf returns a copy of addr's balance.
func (l *Ledger) BalanceOf(addr address) *u256.Uint {
	return l.balance(addr).Clone()
}

// Minted returns a copy of the total ever minted.
func (l *Ledger) Minted() *u256.Uint { return l.minted.Clone() }

// Burned returns a copy of the total ever burned.
func (l *Ledger) Burned() *u256.Uint { return l.burned.Clone() }

// Locked returns a copy of the amount held in escrow by Lock.
func (l *Ledger) Locked() *u256.Uint { return l.locked.Clone() }

// TotalSupply returns minted minus burned: the free balances plus the locked
// amount.
func (l *Ledger) TotalSupply() *u256.Uint {
	return new(u256.Uint).Sub(l.minted, l.burned)
}

// SumBalances adds every free balance. It walks the whole tree, so it is
// meant for tests and audits, not for transactions.
func (l *Ledger) SumBalances() *u256.Uint {
	sum := u256.Zero()
	l.balances.Iterate("", "", func(_ string, v any) bool {
		sum = new(u256.Uint).Add(sum, v.(*u256.Uint))
		return false
	})
	return sum
}

// Accounts returns the number of addresses holding a non-zero balance.
func (l *Ledger) Accounts() int { return l.balances.Size() }

// Mint creates amount and credits it to to.
func (l *Ledger) Mint(to address, amount *u256.Uint) error {
	if err := checkArgs(to, amount); err != nil {
		return err
	}
	minted, overflow := new(u256.Uint).AddOverflow(l.minted, amount)
	if overflow {
		return ErrOverflow
	}
	// A balance never exceeds minted, so it cannot overflow once minted fits.
	l.minted = minted
	l.setBalance(to, new(u256.Uint).Add(l.balance(to), amount))
	return nil
}

// Burn destroys amount from from's balance.
func (l *Ledger) Burn(from address, amount *u256.Uint) error {
	if err := checkArgs(from, amount); err != nil {
		return err
	}
	bal := l.balance(from)
	if bal.Lt(amount) {
		return ErrInsufficientBalance
	}
	l.setBalance(from, new(u256.Uint).Sub(bal, amount))
	l.burned = new(u256.Uint).Add(l.burned, amount)
	return nil
}

// Transfer moves amount from from to to.
func (l *Ledger) Transfer(from, to address, amount *u256.Uint) error {
	if err := checkArgs(from, amount); err != nil {
		return err
	}
	if !to.IsValid() {
		return ErrInvalidAddress
	}
	if from == to {
		return ErrSelfTransfer
	}
	bal := l.balance(from)
	if bal.Lt(amount) {
		return ErrInsufficientBalance
	}
	l.setBalance(from, new(u256.Uint).Sub(bal, amount))
	l.setBalance(to, new(u256.Uint).Add(l.balance(to), amount))
	return nil
}

// Lock moves amount from from's balance into escrow.
func (l *Ledger) Lock(from address, amount *u256.Uint) error {
	if err := checkArgs(from, amount); err != nil {
		return err
	}
	bal := l.balance(from)
	if bal.Lt(amount) {
		return ErrInsufficientBalance
	}
	l.setBalance(from, new(u256.Uint).Sub(bal, amount))
	l.locked = new(u256.Uint).Add(l.locked, amount)
	return nil
}

// Unlock moves amount from escrow to to's balance.
func (l *Ledger) Unlock(to address, amount *u256.Uint) error {
	if err := checkArgs(to, amount); err != nil {
		return err
	}
	if l.locked.Lt(amount) {
		return ErrInsufficientLocked
	}
	l.locked = new(u256.Uint).Sub(l.locked, amount)
	l.setBalance(to, new(u256.Uint).Add(l.balance(to), amount))
	return nil
}

func checkArgs(addr address, amount *u256.Uint) error {
	if !addr.IsValid() {
		return ErrInvalidAddress
	}
	if amount == nil || amount.IsZero() {
		return ErrInvalidAmount
	}
	return nil
}

func (l *Ledger) balance(addr address) *u256.Uint {
	v := l.balances.Get(addr.String())
	if v == nil {
		return u256.Zero()
	}
	return v.(*u256.Uint)
}

func (l *Ledger) setBalance(addr address, v *u256.Uint) {
	if v.IsZero() {
		l.balances.Remove(addr.String())
		return
	}
	l.balances.Set(addr.String(), v)
}
