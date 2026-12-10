// Package denoms is a uint256 denom registry with automatic int64 grc20
// unit wrappers.
//
// A bridge (or anyone) registers a denom with its decimals and becomes its
// minter. A denom is identified by (minter, denom id): the id is chosen by
// the minter, for example an ICS20 trace such as transfer/channel-0/0xabc...
// or ibc/<64 hex>, and two minters can never collide or block each other.
// The display symbol and name are metadata, not unique.
//
// Balances live in uint256. Holders wrap them into standard int64 grc20
// unit tokens (ETH, mETH, uETH, ...), created on first use and listed in
// r/nt/grc20reg/v0, so wallets and DEXes see ordinary grc20 tokens. Each
// denom gets a tag, and its unit token symbols end with it (mETH-1f), so unit
// tokens of two denoms with the same display symbol never share a registry
// key. See gno.land/adr/u256_unit_wrappers.md.
//
// Authorisation: every caller identity comes from cur.Previous(), the realm
// or user that crossed into this realm. A realm calling through another realm
// acts as that intermediate realm, never as the user behind it.
package denoms

import (
	"chain"
	"strconv"
	"strings"

	"gno.land/p/nt/avl/v0"
	"gno.land/p/nt/grc20/v0"
	"gno.land/p/nt/markdown/sanitize/v0"
	"gno.land/p/nt/seqid/v0"
	"gno.land/p/nt/ufmt/v0"
	"gno.land/p/nt/units/v0"
	u256 "gno.land/p/onbloc/uint256/v0"
	"gno.land/r/nt/grc20reg/v0"
)

const (
	// MaxIDLen bounds a denom id; an ICS20 trace hash form ibc/<64 hex> is 68.
	MaxIDLen = 128
	// PageSize is the number of denoms per Render page.
	PageSize = 20

	realmPath  = "gno.land/r/nt/denoms/v0"
	renderPath = "/r/nt/denoms/v0"
	maxInt64   = int64(^uint64(0) >> 1)
)

type denom struct {
	fam        *units.Family
	id         string
	minter     address
	minterPath string // realm path of the minter, empty for a user
}

// unitRef points a unit token symbol back at its denom and display unit.
type unitRef struct {
	d    *denom
	unit string
}

var (
	denoms    avl.Tree // minter + "/" + id -> *denom
	tokens    avl.Tree // unit token symbol -> *unitRef
	nextDenom uint64   // source of denom tags
	nextID    seqid.ID // grc20 token ids
)

// Register creates the denom (caller, id). The caller (cur.Previous())
// becomes its minter. id is the denom identity within the caller's
// namespace, up to MaxIDLen characters of [A-Za-z0-9/:._-] starting with a
// letter or digit; symbol and name are display metadata. It returns the tag
// that ends every unit token symbol of the denom.
func Register(cur realm, id, name, symbol string, decimals int) string {
	if !validID(id) {
		panic("denoms: invalid denom id")
	}
	prev := cur.Previous()
	minter := prev.Address()
	key := denomKey(minter, id)
	if denoms.Has(key) {
		panic("denoms: denom already registered by this minter: " + id)
	}
	nextDenom++
	tag := strconv.FormatUint(nextDenom, 36)
	fam, err := units.NewFamily(name, symbol, decimals, tag)
	checkErr(err)
	d := &denom{fam: fam, id: id, minter: minter, minterPath: prev.PkgPath()}
	for _, u := range fam.Units() {
		if tokens.Has(u.TokenSymbol()) {
			// Tags are unique and symbols cannot hold a dash, so this is
			// unreachable; refuse rather than alias two denoms.
			panic("denoms: unit token symbol taken: " + u.TokenSymbol())
		}
	}
	for _, u := range fam.Units() {
		tokens.Set(u.TokenSymbol(), &unitRef{d: d, unit: u.Symbol()})
	}
	denoms.Set(key, d)
	chain.Emit("DenomRegistered", "minter", minter.String(), "id", id, "symbol", symbol,
		"decimals", strconv.Itoa(decimals), "tag", tag)
	return tag
}

// Mint credits amount (a decimal uint256 string, in base units) of the
// caller's denom id to to.
func Mint(cur realm, id string, to address, amount string) {
	d := mustOwn(cur, id)
	checkErr(d.fam.Mint(to, parse(amount)))
	chain.Emit("Mint", "minter", d.minter.String(), "id", id, "to", to.String(), "amount", amount)
}

// MintWrapped mints amount base units of the caller's denom id to to and
// wraps as many whole units of unit (a display symbol such as "uETH") as it
// can for to, leaving the remainder in to's uint256 balance. It returns the
// wrapped units. This is the bridge receive path: the user gets a plain grc20
// balance in one call.
//
// A receive never fails on the unit's int64 cap: if wrapping would overflow
// the unit's supply, the whole amount stays in to's uint256 balance, the
// call returns 0 and the Mint event carries "fallback", "supply_overflow".
func MintWrapped(cur realm, id string, to address, amount string, unit string) int64 {
	d := mustOwn(cur, id)
	v := parse(amount)
	u, err := d.fam.Unit(unit)
	checkErr(err)
	checkErr(d.fam.Mint(to, v))
	q := new(u256.Uint).Div(v, u.Factor()) // fresh operands, no aliasing
	if q.IsZero() {
		chain.Emit("Mint", "minter", d.minter.String(), "id", id, "to", to.String(), "amount", amount, "wrapped", "0")
		return 0
	}
	n, overflow := q.Uint64WithOverflow()
	if overflow || n > uint64(maxInt64) || !d.fam.CanWrap(unit, int64(n)) {
		chain.Emit("Mint", "minter", d.minter.String(), "id", id, "to", to.String(), "amount", amount,
			"wrapped", "0", "fallback", "supply_overflow")
		return 0
	}
	ensureUnit(cur, d, unit)
	checkErr(d.fam.Wrap(to, unit, int64(n)))
	chain.Emit("Mint", "minter", d.minter.String(), "id", id, "to", to.String(), "amount", amount,
		"wrapped", strconv.FormatInt(int64(n), 10), "unit", u.TokenSymbol())
	return int64(n)
}

// Burn destroys amount base units of the caller's denom id from the
// caller's own uint256 balance. A minter never burns from anyone else: a
// holder sending back first unwraps and transfers to the minter, or approves
// the minter on a unit token so the minter pulls, unwraps and burns.
func Burn(cur realm, id string, amount string) {
	d := mustOwn(cur, id)
	checkErr(d.fam.Burn(d.minter, parse(amount)))
	chain.Emit("Burn", "minter", d.minter.String(), "id", id, "amount", amount)
}

// Transfer moves amount base units of the caller's uint256 balance of the
// denom (minter, id) to to.
func Transfer(cur realm, minter address, id string, to address, amount string) {
	d := mustDenom(minter, id)
	from := cur.Previous().Address()
	checkErr(d.fam.Transfer(from, to, parse(amount)))
	chain.Emit("Transfer", "minter", minter.String(), "id", id, "from", from.String(), "to", to.String(), "amount", amount)
}

// The unit entry points take a unit token symbol, such as "uETH-1f", which
// names one unit of one denom.

// Wrap locks the caller's base units and mints amount of the unit token to
// the caller.
func Wrap(cur realm, token string, amount int64) {
	r := mustRef(token)
	ensureUnit(cur, r.d, r.unit)
	checkErr(r.d.fam.Wrap(cur.Previous().Address(), r.unit, amount))
}

// Unwrap burns amount of the caller's unit token and credits its base value.
func Unwrap(cur realm, token string, amount int64) {
	r := mustRef(token)
	checkErr(r.d.fam.Unwrap(cur.Previous().Address(), r.unit, amount))
}

// Convert turns amount of the caller's from-unit into to-units at the exact
// fixed rate. It floors; the remainder stays in from. Returns (out, rem).
func Convert(cur realm, from, to string, amount int64) (int64, int64) {
	src, dst := mustPair(from, to)
	ensureUnit(cur, dst.d, dst.unit)
	out, rem, err := src.d.fam.Convert(cur.Previous().Address(), src.unit, dst.unit, amount)
	checkErr(err)
	return out, rem
}

// TransferUnit and ApproveUnit are the grc20 entry points of the unit tokens
// for users and realms that call this realm directly. Realms can also move
// unit tokens they hold through r/nt/grc20reg/v0.

// TransferUnit moves amount of the caller's unit tokens to to.
func TransferUnit(cur realm, token string, to address, amount int64) {
	r := mustRef(token)
	checkErr(r.d.fam.TransferUnit(r.unit, cur.Previous().Address(), to, amount))
}

// ApproveUnit lets spender draw amount of the caller's unit tokens, for
// example a DEX pool, or a bridge pulling a return, through
// grc20reg.TransferFrom.
func ApproveUnit(cur realm, token string, spender address, amount int64) {
	r := mustRef(token)
	checkErr(r.d.fam.ApproveUnit(r.unit, cur.Previous().Address(), spender, amount))
}

// Queries.

// BalanceOf returns addr's uint256 balance of (minter, id) as a decimal.
func BalanceOf(minter address, id string, addr address) string {
	return mustDenom(minter, id).fam.BalanceOf(addr).Dec()
}

// TotalSupply returns minted minus burned base units of (minter, id).
func TotalSupply(minter address, id string) string {
	return mustDenom(minter, id).fam.TotalSupply().Dec()
}

// Locked returns the base units held in escrow behind the unit tokens.
func Locked(minter address, id string) string {
	return mustDenom(minter, id).fam.Locked().Dec()
}

// Units lists the unit token symbols of (minter, id), whole unit first,
// comma separated.
func Units(minter address, id string) string {
	var out []string
	for _, u := range mustDenom(minter, id).fam.Units() {
		out = append(out, u.TokenSymbol())
	}
	return strings.Join(out, ",")
}

// DenomOf returns the minter and denom id behind a unit token symbol.
func DenomOf(token string) (address, string) {
	r := mustRef(token)
	return r.d.minter, r.d.id
}

// UnitBalanceOf returns addr's balance of a unit token, 0 if not created yet.
func UnitBalanceOf(token string, addr address) int64 {
	u := mustUnit(token)
	if u.Token() == nil {
		return 0
	}
	return u.Token().BalanceOf(addr)
}

// UnitTokenKey returns the r/nt/grc20reg/v0 key of a unit token, empty if
// it was not created yet.
func UnitTokenKey(token string) string {
	if mustUnit(token).Token() == nil {
		return ""
	}
	return realmPath + "." + token
}

// Quote previews Convert without changing state.
func Quote(from, to string, amount int64) (int64, int64) {
	src, dst := mustPair(from, to)
	out, rem, err := src.d.fam.Quote(src.unit, dst.unit, amount)
	checkErr(err)
	return out, rem
}

// CheckInvariant reports whether the units of (minter, id) are exactly
// backed. It walks every balance; call it from queries and tests, not from
// transactions.
func CheckInvariant(minter address, id string) bool {
	return mustDenom(minter, id).fam.CheckInvariant()
}

// Render lists denoms, PageSize per page with ?page=N, or shows one denom
// at <minter address>/<denom id>.
func Render(path string) string {
	if path == "" || strings.HasPrefix(path, "?") {
		return renderHome(path)
	}
	i := strings.Index(path, "/")
	if i < 0 {
		return "Unknown denom."
	}
	minter := address(path[:i])
	if !minter.IsValid() {
		return "Unknown denom."
	}
	d := getDenom(minter, path[i+1:])
	if d == nil {
		return "Unknown denom."
	}
	return renderDenom(d)
}

func renderHome(path string) string {
	total := denoms.Size()
	if total == 0 {
		return "# Denoms\n\nNo denom registered yet.\n"
	}
	pages := (total + PageSize - 1) / PageSize
	page := 1
	if strings.HasPrefix(path, "?page=") {
		p, err := strconv.Atoi(path[len("?page="):])
		if err != nil || p < 1 || p > pages {
			return "Unknown page."
		}
		page = p
	}
	s := "# Denoms\n\nuint256 denoms with int64 grc20 units. A denom is its minter plus its id: the same symbol from two minters is two denoms.\n\n"
	denoms.IterateByOffset((page-1)*PageSize, PageSize, func(_ string, v any) bool {
		d := v.(*denom)
		s += ufmt.Sprintf("- [%s](%s:%s) `%s` by `%s`: %d decimals, supply %s\n",
			d.fam.Symbol(), renderPath, denomKey(d.minter, d.id), d.id, d.minterName(),
			d.fam.Decimals(), d.fam.TotalSupply().Dec())
		return false
	})
	if pages > 1 {
		s += ufmt.Sprintf("\nPage %d of %d.", page, pages)
		if page > 1 {
			s += ufmt.Sprintf(" [previous](%s:?page=%d)", renderPath, page-1)
		}
		if page < pages {
			s += ufmt.Sprintf(" [next](%s:?page=%d)", renderPath, page+1)
		}
		s += "\n"
	}
	return s
}

func renderDenom(d *denom) string {
	f := d.fam
	s := ufmt.Sprintf("# %s (%s)\n\n", sanitize.InlineText(f.Name()), f.Symbol())
	s += ufmt.Sprintf("- minter: `%s`\n- denom id: `%s`\n- decimals: %d\n- total supply: %s\n- uint256 held: %s\n- wrapped: %s\n- holders: %d\n\n",
		d.minterName(), d.id, f.Decimals(), f.TotalSupply().Dec(),
		new(u256.Uint).Sub(f.TotalSupply(), f.Locked()).Dec(), f.Locked().Dec(), f.Accounts())
	s += "| unit token | base units each | supply |\n|---|---|---|\n"
	for _, u := range f.Units() {
		supply := "not created"
		if u.Token() != nil {
			supply = strconv.FormatInt(u.Supply(), 10)
		}
		s += ufmt.Sprintf("| %s | %s | %s |\n", u.TokenSymbol(), u.Factor().Dec(), supply)
	}
	return s
}

// minterName is the minter's realm path, or its address for a user.
func (d *denom) minterName() string {
	if d.minterPath != "" {
		return d.minterPath
	}
	return d.minter.String()
}

// ensureUnit creates and registers a unit token on first use. cur is this
// realm's own crossing token, so grc20.NewToken binds the token here.
func ensureUnit(cur realm, d *denom, unit string) {
	u, err := d.fam.Unit(unit)
	checkErr(err)
	if u.Token() != nil {
		return
	}
	tok, led := grc20.NewToken(d.fam.UnitName(u), u.TokenSymbol(), 0, nextID.Next(), cur)
	checkErr(d.fam.Attach(unit, tok, led))
	grc20reg.Register(cross(cur), tok, "")
}

func denomKey(minter address, id string) string {
	return minter.String() + "/" + id
}

func validID(id string) bool {
	if id == "" || len(id) > MaxIDLen {
		return false
	}
	for i, c := range id {
		alnum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if alnum {
			continue
		}
		if i == 0 || !strings.ContainsRune("/:._-", c) {
			return false
		}
	}
	return true
}

// mustOwn finds the caller's own denom id: a minter can only ever reach
// denoms in its own namespace.
func mustOwn(cur realm, id string) *denom {
	return mustDenom(cur.Previous().Address(), id)
}

func getDenom(minter address, id string) *denom {
	v := denoms.Get(denomKey(minter, id))
	if v == nil {
		return nil
	}
	return v.(*denom)
}

func mustDenom(minter address, id string) *denom {
	d := getDenom(minter, id)
	if d == nil {
		panic("denoms: unknown denom " + id + " of " + minter.String())
	}
	return d
}

func mustRef(token string) *unitRef {
	v := tokens.Get(token)
	if v == nil {
		panic("denoms: unknown unit token " + token)
	}
	return v.(*unitRef)
}

func mustPair(from, to string) (*unitRef, *unitRef) {
	src, dst := mustRef(from), mustRef(to)
	if src.d != dst.d {
		panic("denoms: units belong to different denoms")
	}
	return src, dst
}

func mustUnit(token string) *units.Unit {
	r := mustRef(token)
	u, err := r.d.fam.Unit(r.unit)
	checkErr(err)
	return u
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
