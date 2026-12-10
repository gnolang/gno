// Package denoms is a uint256 denom registry with automatic int64 grc20
// unit wrappers.
//
// A bridge (or anyone) registers a denom with its decimals and becomes its
// minter. Balances live in uint256. Holders wrap them into standard int64
// grc20 unit tokens (ETH, mETH, uETH, ...), created on first use and listed
// in r/nt/grc20reg/v0, so wallets and DEXes see ordinary grc20 tokens. See
// gno.land/adr/u256_unit_wrappers.md.
//
// Authorisation: every caller identity comes from cur.Previous(), the realm
// or user that crossed into this realm. A realm calling through another realm
// acts as that intermediate realm, never as the user behind it.
package denoms

import (
	"chain"
	"strconv"
	"strings"

	"gno.land/p/moul/md/v0"
	"gno.land/p/moul/units/v0"
	"gno.land/p/nt/avl/v0"
	"gno.land/p/nt/grc20/v0"
	"gno.land/p/nt/seqid/v0"
	"gno.land/p/nt/ufmt/v0"
	u256 "gno.land/p/onbloc/uint256/v0"
	"gno.land/r/nt/grc20reg/v0"
)

type denom struct {
	fam    *units.Family
	minter address
}

var (
	denoms  avl.Tree // base symbol -> *denom
	symbols avl.Tree // every reserved unit symbol -> base symbol
	nextID  seqid.ID
)

// Register creates a denom. The caller (cur.Previous()) becomes its minter.
// Every unit symbol the denom derives is reserved, so no other denom can
// later claim, say, mETH.
func Register(cur realm, name, symbol string, decimals int) {
	fam, err := units.NewFamily(name, symbol, decimals)
	checkErr(err)
	syms := units.UnitSymbols(symbol, decimals)
	for _, s := range syms {
		if symbols.Has(s) {
			panic("denoms: symbol already reserved: " + s)
		}
	}
	for _, s := range syms {
		symbols.Set(s, symbol)
	}
	minter := cur.Previous().Address()
	denoms.Set(symbol, &denom{fam: fam, minter: minter})
	chain.Emit("DenomRegistered", "symbol", symbol, "decimals", strconv.Itoa(decimals), "minter", minter.String())
}

// Mint credits amount (a decimal uint256 string, in base units) to to.
// Only the denom's minter may call it.
func Mint(cur realm, symbol string, to address, amount string) {
	d := mustMinter(cur, symbol)
	checkErr(d.fam.Base().Mint(to, parse(amount)))
	chain.Emit("Mint", "symbol", symbol, "to", to.String(), "amount", amount)
}

// MintWrapped mints amount base units to to and wraps as many whole units of
// unit as it can for to, leaving the remainder in to's uint256 balance. It
// returns the wrapped units. This is the bridge receive path: the user gets
// a plain grc20 balance in one call. Minter only.
func MintWrapped(cur realm, symbol string, to address, amount string, unit string) int64 {
	d := mustMinter(cur, symbol)
	v := parse(amount)
	checkErr(d.fam.Base().Mint(to, v))
	u, err := d.fam.Unit(unit)
	checkErr(err)
	q := new(u256.Uint).Div(v, u.Factor()) // fresh operands, no aliasing
	if q.IsZero() {
		return 0
	}
	n, overflow := q.Uint64WithOverflow()
	if overflow || n > uint64(maxInt64) {
		panic(units.ErrSupplyOverflow)
	}
	ensureUnit(cur, d, unit)
	checkErr(d.fam.Wrap(to, unit, int64(n)))
	chain.Emit("Mint", "symbol", symbol, "to", to.String(), "amount", amount, "wrapped", unit)
	return int64(n)
}

// Burn destroys amount base units from from's uint256 balance. Minter only:
// like an ICS20 voucher, the minter holds burn authority over the denom.
func Burn(cur realm, symbol string, from address, amount string) {
	d := mustMinter(cur, symbol)
	checkErr(d.fam.Base().Burn(from, parse(amount)))
	chain.Emit("Burn", "symbol", symbol, "from", from.String(), "amount", amount)
}

// Transfer moves amount base units of the caller's uint256 balance to to.
func Transfer(cur realm, symbol string, to address, amount string) {
	d := mustDenom(symbol)
	from := cur.Previous().Address()
	checkErr(d.fam.Base().Transfer(from, to, parse(amount)))
	chain.Emit("Transfer", "symbol", symbol, "from", from.String(), "to", to.String(), "amount", amount)
}

// Wrap locks the caller's base units and mints amount of unit to the caller.
func Wrap(cur realm, unit string, amount int64) {
	d := mustDenomOfUnit(unit)
	ensureUnit(cur, d, unit)
	checkErr(d.fam.Wrap(cur.Previous().Address(), unit, amount))
}

// Unwrap burns amount of the caller's unit and credits its base value.
func Unwrap(cur realm, unit string, amount int64) {
	d := mustDenomOfUnit(unit)
	checkErr(d.fam.Unwrap(cur.Previous().Address(), unit, amount))
}

// Convert turns amount of the caller's from-unit into to-units at the exact
// fixed rate. It floors; the remainder stays in from. Returns (out, rem).
func Convert(cur realm, from, to string, amount int64) (int64, int64) {
	d := mustDenomOfUnit(from)
	if dt := mustDenomOfUnit(to); dt != d {
		panic("denoms: units belong to different denoms")
	}
	ensureUnit(cur, d, to)
	out, rem, err := d.fam.Convert(cur.Previous().Address(), from, to, amount)
	checkErr(err)
	return out, rem
}

// TransferUnit and ApproveUnit are the grc20 entry points of the unit tokens
// for users and realms that call this realm directly. Realms can also move
// unit tokens they hold through r/nt/grc20reg/v0.

// TransferUnit moves amount of the caller's unit tokens to to.
func TransferUnit(cur realm, unit string, to address, amount int64) {
	led := mustLedger(unit)
	checkErr(led.Transfer(cur.Previous().Address(), to, amount))
}

// ApproveUnit lets spender draw amount of the caller's unit tokens, for
// example a DEX pool through grc20reg.TransferFrom.
func ApproveUnit(cur realm, unit string, spender address, amount int64) {
	led := mustLedger(unit)
	checkErr(led.Approve(cur.Previous().Address(), spender, amount))
}

// Queries.

// BalanceOf returns addr's uint256 balance of symbol as a decimal string.
func BalanceOf(symbol string, addr address) string {
	return mustDenom(symbol).fam.Base().BalanceOf(addr).Dec()
}

// UnitBalanceOf returns addr's balance of a unit token, 0 if not created yet.
func UnitBalanceOf(unit string, addr address) int64 {
	u := mustUnit(unit)
	if u.Token() == nil {
		return 0
	}
	return u.Token().BalanceOf(addr)
}

// TotalSupply returns minted minus burned base units of symbol.
func TotalSupply(symbol string) string {
	return mustDenom(symbol).fam.Base().TotalSupply().Dec()
}

// Locked returns the base units held in escrow behind the unit tokens.
func Locked(symbol string) string {
	return mustDenom(symbol).fam.Base().Locked().Dec()
}

// Minter returns the address allowed to mint and burn symbol.
func Minter(symbol string) address {
	return mustDenom(symbol).minter
}

// Units lists the unit symbols of symbol, biggest first, comma separated.
func Units(symbol string) string {
	var out []string
	for _, u := range mustDenom(symbol).fam.Units() {
		out = append(out, u.Symbol())
	}
	return strings.Join(out, ",")
}

// UnitTokenKey returns the r/nt/grc20reg/v0 key of a unit, empty if the unit
// token was not created yet.
func UnitTokenKey(unit string) string {
	if mustUnit(unit).Token() == nil {
		return ""
	}
	return realmPath + "." + unit
}

// Quote previews Convert without changing state.
func Quote(from, to string, amount int64) (int64, int64) {
	out, rem, err := mustDenomOfUnit(from).fam.Quote(from, to, amount)
	checkErr(err)
	return out, rem
}

// CheckInvariant reports whether symbol's units are exactly backed. It walks
// every balance; call it from queries and tests, not from transactions.
func CheckInvariant(symbol string) bool {
	return mustDenom(symbol).fam.CheckInvariant()
}

// Render lists denoms, their units and supplies.
func Render(path string) string {
	if path != "" {
		d := getDenom(path)
		if d == nil {
			return "Unknown denom."
		}
		return renderDenom(d)
	}
	if denoms.Size() == 0 {
		return "# Denoms\n\nNo denom registered yet.\n"
	}
	s := "# Denoms\n\nuint256 denoms with int64 grc20 units.\n\n"
	denoms.Iterate("", "", func(k string, v any) bool {
		d := v.(*denom)
		s += ufmt.Sprintf("- [%s](%s:%s): %d decimals, supply %s\n",
			d.fam.Symbol(), renderPath, d.fam.Symbol(), d.fam.Decimals(), d.fam.Base().TotalSupply().Dec())
		return false
	})
	return s
}

func renderDenom(d *denom) string {
	f := d.fam
	b := f.Base()
	s := ufmt.Sprintf("# %s (%s)\n\n", md.EscapeText(f.Name()), f.Symbol())
	s += ufmt.Sprintf("- decimals: %d\n- minter: %s\n- total supply: %s\n- uint256 held: %s\n- wrapped: %s\n- holders: %d\n\n",
		f.Decimals(), d.minter.String(), b.TotalSupply().Dec(), new(u256.Uint).Sub(b.TotalSupply(), b.Locked()).Dec(), b.Locked().Dec(), b.Accounts())
	s += "| unit | base units each | supply |\n|---|---|---|\n"
	for _, u := range f.Units() {
		supply := "not created"
		if u.Token() != nil {
			supply = strconv.FormatInt(u.Supply(), 10)
		}
		s += ufmt.Sprintf("| %s | %s | %s |\n", u.Symbol(), u.Factor().Dec(), supply)
	}
	return s
}

const (
	realmPath  = "gno.land/r/moul/denoms/v0"
	renderPath = "/r/moul/denoms/v0"
	maxInt64   = int64(^uint64(0) >> 1)
)

// ensureUnit creates and registers a unit token on first use. cur is this
// realm's own crossing token, so grc20.NewToken binds the token here.
func ensureUnit(cur realm, d *denom, unit string) {
	u, err := d.fam.Unit(unit)
	checkErr(err)
	if u.Token() != nil {
		return
	}
	tok, led := grc20.NewToken(d.fam.UnitName(u), unit, 0, nextID.Next(), cur)
	checkErr(d.fam.Attach(unit, tok, led))
	grc20reg.Register(cross(cur), tok, "")
}

func mustMinter(cur realm, symbol string) *denom {
	d := mustDenom(symbol)
	if cur.Previous().Address() != d.minter {
		panic("denoms: caller is not the minter of " + symbol)
	}
	return d
}

func getDenom(symbol string) *denom {
	v := denoms.Get(symbol)
	if v == nil {
		return nil
	}
	return v.(*denom)
}

func mustDenom(symbol string) *denom {
	d := getDenom(symbol)
	if d == nil {
		panic("denoms: unknown denom " + symbol)
	}
	return d
}

func mustDenomOfUnit(unit string) *denom {
	v := symbols.Get(unit)
	if v == nil {
		panic("denoms: unknown unit " + unit)
	}
	return mustDenom(v.(string))
}

func mustUnit(unit string) *units.Unit {
	u, err := mustDenomOfUnit(unit).fam.Unit(unit)
	checkErr(err)
	return u
}

func mustLedger(unit string) *grc20.PrivateLedger {
	led := mustDenomOfUnit(unit).fam.UnitLedger(unit)
	if led == nil {
		panic("denoms: unit token not created yet: " + unit)
	}
	return led
}

func parse(amount string) *u256.Uint {
	v, err := u256.FromDecimal(amount)
	if err != nil {
		panic("denoms: invalid amount " + amount)
	}
	return v
}

func checkErr(err error) {
	if err != nil {
		panic(err)
	}
}
