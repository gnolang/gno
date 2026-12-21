// Package units lets the realm that owns a uint256 token hand it to gno as
// plain int64 grc20 tokens, one per SI unit, at an exact fixed rate.
//
// There is no registry realm. The realm that owns a uint256 denom (an IBC
// bridge, or any app) embeds one Family per denom: the Family holds the
// denom's uint256 ledger and its unit tokens, and lives in that realm's
// state.
//
// A unit is a 64-bit window of the uint256 amount: a decimal shift such that
// amounts are int64 multiples of 10^k base units. A denom with D decimals (ETH
// has 18, BTC has 8) gets one unit every three decimals, from the whole token
// down to the finest SI step that is still a whole number of base units: ETH,
// mETH, uETH, nETH, pETH, fETH, aETH. There is no unit above the whole token:
// METH (mega) and mETH (milli) differ only by case, and an int64 of whole
// tokens already counts 9.2e18 of them.
//
// A unit token counts its own unit: one atom of mETH is one milli-ether, so
// its grc20 decimals are 0 and the number a wallet shows is the number of
// mETH. A unit at exponent e (decimals kept of the whole token, e = 3 for
// milli) is worth 10^(D-e) base units.
//
// Conversions are exact at a fixed rate:
//
//   - Wrap locks amount x 10^(D-e) uint256 base units and mints amount units.
//   - Unwrap burns units and unlocks their base value.
//   - Convert moves value from one unit to another, floors, and leaves the
//     remainder in the source unit.
//   - MintWrapped is the receive path: it mints base units and wraps as many
//     whole units as fit, falling back to the uint256 balance when the unit's
//     int64 supply would overflow.
//
// Nothing ever lets a unit's int64 supply overflow: a Wrap or Convert that
// would is refused before any state changes.
//
// # Unit tokens and grc20reg
//
// Unit tokens are created on demand by Ensure, on the first Wrap into a unit,
// or eagerly by an owner that ensures every unit at once. Ensure takes the
// owning realm's cur: grc20.NewToken binds each token to that realm. A p/
// package cannot use cross, so the Family hands every newly created token
// back and the owner registers it itself:
//
//	if tok, created, _ := fam.Ensure("uETH", cur); created {
//		grc20reg.Register(cross(cur), tok, "")
//	}
//
// grc20reg keys a token by the registering realm's path plus its symbol, so
// the unit tokens of two owners never collide: a bridge's mETH is
// gno.land/r/<bridge>.mETH, and nobody else can register under that path.
// Inside one owner, two denoms with the same display symbol need a tag
// (NewFamily's last argument), appended after a dash: mUSDC-b.
//
// # Authority
//
// A Family has no authority model of its own. Every mutating method (Mint,
// Burn, Transfer, Wrap, Unwrap, Convert, TransferUnit, ApproveUnit,
// MintWrapped) acts with the owner realm's full power, so only the owning
// realm may call them, deciding who may act on whose balance from
// cur.Previous(). A realm must never return a *Family from a getter, nor store
// it where another realm can reach it: anyone holding one can mint. The Unit
// and grc20.Token values it hands out have read methods only, and the ledgers
// inside never leave it.
package units

import (
	"errors"
	"math"

	u256 "gno.land/p/gnoswap/uint256/v1"
	"gno.land/p/nt/grc20/v0"
	"gno.land/p/nt/seqid/v0"
	"gno.land/p/nt/u256ledger/v0"
)

const (
	// MaxDecimals bounds D so that every unit has an SI prefix (q, 1e-30).
	MaxDecimals = 30
	// MaxSymbolLen leaves room for a one-letter prefix within grc20's 11.
	MaxSymbolLen = grc20.MaxSymbolLen - 1
	// MaxTagLen bounds the optional tag appended to unit token symbols.
	MaxTagLen = 8
)

var (
	ErrInvalidDecimals = errors.New("units: decimals out of range")
	ErrInvalidSymbol   = errors.New("units: invalid symbol")
	ErrInvalidTag      = errors.New("units: invalid tag")
	ErrSymbolTooLong   = errors.New("units: unit token symbol longer than grc20 allows")
	ErrInvalidName     = errors.New("units: invalid name")
	ErrUnknownUnit     = errors.New("units: unknown unit")
	ErrNotCreated      = errors.New("units: unit token not created, call Ensure first")
	ErrInvalidAmount   = errors.New("units: amount must be positive")
	ErrSupplyOverflow  = errors.New("units: unit supply would overflow int64")
	ErrSameUnit        = errors.New("units: source and target unit are the same")
	ErrBelowUnit       = errors.New("units: amount is below one target unit")
)

var prefixes = map[int]string{
	0: "", 3: "m", 6: "u", 9: "n", 12: "p", 15: "f", 18: "a", 21: "z", 24: "y", 27: "r", 30: "q",
}

// Unit is one int64 representation of a denom.
type Unit struct {
	symbol      string // display symbol, mETH
	tokenSymbol string // grc20 symbol, mETH or mETH-<tag>
	exp         int
	factor      *u256.Uint // 10^(D-exp) base units per unit
	token       *grc20.Token
	ledger      *grc20.PrivateLedger
}

// Symbol returns the display symbol, for example "mETH".
func (u *Unit) Symbol() string { return u.symbol }

// TokenSymbol returns the grc20 symbol of the unit token: the display symbol,
// plus "-" and the tag for a tagged family.
func (u *Unit) TokenSymbol() string { return u.tokenSymbol }

// Exp returns the decimals of the whole token this unit keeps: 3 for milli.
func (u *Unit) Exp() int { return u.exp }

// Factor returns a copy of the base units per unit.
func (u *Unit) Factor() *u256.Uint { return u.factor.Clone() }

// Token returns the unit's grc20 token, or nil before Ensure. A Token only
// has read methods.
func (u *Unit) Token() *grc20.Token { return u.token }

// Supply returns the unit's int64 supply, 0 before Ensure.
func (u *Unit) Supply() int64 {
	if u.token == nil {
		return 0
	}
	return u.token.TotalSupply()
}

// BaseValue returns amount units in base units. amount x factor always fits:
// 2^63 x 10^30 is far below 2^256.
func (u *Unit) BaseValue(amount int64) (*u256.Uint, error) {
	if amount <= 0 {
		return nil, ErrInvalidAmount
	}
	return new(u256.Uint).Mul(u256.NewUint(uint64(amount)), u.factor), nil
}

// Family is a denom: its uint256 ledger and its derived units. It belongs in
// the state of the realm that owns the denom, and nowhere else.
type Family struct {
	name     string
	symbol   string
	decimals int
	tag      string
	base     *u256ledger.Ledger
	units    []*Unit // whole unit first, finest last
	ids      seqid.ID
}

// NewFamily validates the denom and derives its units. tag is normally
// empty; set it only to tell apart two denoms with the same symbol in one
// owner realm, and every unit token symbol then ends with "-" + tag. Units
// have no token until Ensure.
func NewFamily(name, symbol string, decimals int, tag string) (*Family, error) {
	// Unit token names are name + " (" + unit symbol + ")".
	if name == "" || len(name) > grc20.MaxNameLen-grc20.MaxSymbolLen-3 {
		return nil, ErrInvalidName
	}
	for _, c := range name {
		if c < 0x20 || c == 0x7f {
			return nil, ErrInvalidName
		}
	}
	if len(symbol) > MaxSymbolLen || !alnum(symbol) {
		return nil, ErrInvalidSymbol
	}
	if tag != "" && (len(tag) > MaxTagLen || !alnum(tag)) {
		return nil, ErrInvalidTag
	}
	if decimals < 0 || decimals > MaxDecimals {
		return nil, ErrInvalidDecimals
	}
	suffix := ""
	if tag != "" {
		suffix = "-" + tag
	}
	f := &Family{name: name, symbol: symbol, decimals: decimals, tag: tag, base: u256ledger.New()}
	for exp := 0; exp <= decimals; exp += 3 {
		s := prefixes[exp] + symbol
		if len(s+suffix) > grc20.MaxSymbolLen {
			return nil, ErrSymbolTooLong
		}
		f.units = append(f.units, &Unit{
			symbol:      s,
			tokenSymbol: s + suffix,
			exp:         exp,
			factor:      pow10(decimals - exp),
		})
	}
	return f, nil
}

func (f *Family) Name() string   { return f.name }
func (f *Family) Symbol() string { return f.symbol }
func (f *Family) Decimals() int  { return f.decimals }
func (f *Family) Tag() string    { return f.tag }
func (f *Family) Units() []*Unit { return f.units }

// Unit finds a unit by display symbol.
func (f *Family) Unit(symbol string) (*Unit, error) {
	for _, u := range f.units {
		if u.symbol == symbol {
			return u, nil
		}
	}
	return nil, ErrUnknownUnit
}

// Read-only views of the uint256 ledger.

func (f *Family) BalanceOf(addr address) *u256.Uint { return f.base.BalanceOf(addr) }
func (f *Family) TotalSupply() *u256.Uint           { return f.base.TotalSupply() }
func (f *Family) Locked() *u256.Uint                { return f.base.Locked() }
func (f *Family) Accounts() int                     { return f.base.Accounts() }

// Ensure creates the unit's grc20 token if it does not exist yet, bound to
// rlm, which must be the owning realm's current cur. It returns the token and
// whether this call created it: a new token is not registered anywhere, and
// the owner registers it in grc20reg with its own cross(cur). An owner that
// wants every unit up front loops over Units.
func (f *Family) Ensure(symbol string, rlm realm) (*grc20.Token, bool, error) {
	u, err := f.Unit(symbol)
	if err != nil {
		return nil, false, err
	}
	if u.token != nil {
		return u.token, false, nil
	}
	u.token, u.ledger = grc20.NewToken(f.name+" ("+u.symbol+")", u.tokenSymbol, 0, f.ids.Next(), rlm)
	return u.token, true, nil
}

// Mint credits amount base units to to.
func (f *Family) Mint(to address, amount *u256.Uint) error { return f.base.Mint(to, amount) }

// Burn destroys amount base units of from's free uint256 balance. A bridge
// burns only its own balance: holders send value back to it first.
func (f *Family) Burn(from address, amount *u256.Uint) error { return f.base.Burn(from, amount) }

// Transfer moves amount free base units from from to to.
func (f *Family) Transfer(from, to address, amount *u256.Uint) error {
	return f.base.Transfer(from, to, amount)
}

// TransferUnit moves amount of a unit token from from to to.
func (f *Family) TransferUnit(symbol string, from, to address, amount int64) error {
	u, err := f.created(symbol)
	if err != nil {
		return err
	}
	return u.ledger.Transfer(from, to, amount)
}

// ApproveUnit sets spender's allowance on owner's unit tokens.
func (f *Family) ApproveUnit(symbol string, owner, spender address, amount int64) error {
	u, err := f.created(symbol)
	if err != nil {
		return err
	}
	return u.ledger.Approve(owner, spender, amount)
}

// CanWrap reports whether amount more of the unit fits its int64 supply. A
// unit with no token yet has an empty supply.
func (f *Family) CanWrap(symbol string, amount int64) bool {
	u, err := f.Unit(symbol)
	if err != nil || amount <= 0 {
		return false
	}
	return amount <= math.MaxInt64-u.Supply()
}

// Wrap locks owner's base units and mints amount of the unit to owner.
func (f *Family) Wrap(owner address, symbol string, amount int64) error {
	u, err := f.created(symbol)
	if err != nil {
		return err
	}
	v, err := u.BaseValue(amount)
	if err != nil {
		return err
	}
	if !f.CanWrap(symbol, amount) {
		return ErrSupplyOverflow
	}
	if err := f.base.Lock(owner, v); err != nil {
		return err
	}
	return u.ledger.Mint(owner, amount)
}

// Unwrap burns amount of the unit from owner and unlocks its base value.
func (f *Family) Unwrap(owner address, symbol string, amount int64) error {
	u, err := f.created(symbol)
	if err != nil {
		return err
	}
	v, err := u.BaseValue(amount)
	if err != nil {
		return err
	}
	if err := u.ledger.Burn(owner, amount); err != nil {
		return err
	}
	return f.base.Unlock(owner, v)
}

// MintWrapped mints amount base units to to, then wraps as many whole units
// of symbol as it can for to; the remainder stays in to's uint256 balance.
// It returns the wrapped units. It never fails on the unit's int64 cap: if
// wrapping would overflow the unit's supply, everything stays in uint256 and
// fallback is true. The unit's token must exist (Ensure) unless nothing is
// wrapped.
func (f *Family) MintWrapped(to address, amount *u256.Uint, symbol string) (wrapped int64, fallback bool, err error) {
	u, err := f.Unit(symbol)
	if err != nil {
		return 0, false, err
	}
	if amount == nil || amount.IsZero() {
		return 0, false, ErrInvalidAmount
	}
	// Decide before any state changes. The library's Div builds the
	// quotient in a local before writing z, so aliasing is safe; the
	// receiver is fresh anyway so amount is never touched.
	q := new(u256.Uint).Div(amount, u.factor)
	n, overflow := q.Uint64WithOverflow()
	switch {
	case q.IsZero():
	case overflow || n > math.MaxInt64 || !f.CanWrap(symbol, int64(n)):
		fallback, n = true, 0
	case u.token == nil:
		return 0, false, ErrNotCreated
	}
	if err := f.base.Mint(to, amount); err != nil {
		return 0, false, err
	}
	if n == 0 {
		return 0, fallback, nil
	}
	if err := f.Wrap(to, symbol, int64(n)); err != nil {
		return 0, false, err
	}
	return int64(n), false, nil
}

// Quote computes a conversion without touching state: out target units and
// rem source units that stay behind.
func (f *Family) Quote(from, to string, amount int64) (out, rem int64, err error) {
	src, err := f.Unit(from)
	if err != nil {
		return 0, 0, err
	}
	dst, err := f.Unit(to)
	if err != nil {
		return 0, 0, err
	}
	return quote(src, dst, amount)
}

func quote(src, dst *Unit, amount int64) (out, rem int64, err error) {
	if src == dst {
		return 0, 0, ErrSameUnit
	}
	if amount <= 0 {
		return 0, 0, ErrInvalidAmount
	}
	if dst.exp > src.exp {
		// Finer target: exact multiply.
		m, ok := pow10i64(dst.exp - src.exp)
		if !ok || amount > math.MaxInt64/m {
			return 0, 0, ErrSupplyOverflow
		}
		return amount * m, 0, nil
	}
	// Coarser target: floor, remainder stays in the source unit.
	d, ok := pow10i64(src.exp - dst.exp)
	if !ok || amount < d {
		return 0, 0, ErrBelowUnit
	}
	return amount / d, amount % d, nil
}

// Convert burns amount-rem of the source unit from owner and mints out of
// the target unit, where (out, rem) is the Quote. The uint256 escrow does not
// move: (amount-rem) x factor(from) == out x factor(to).
func (f *Family) Convert(owner address, from, to string, amount int64) (out, rem int64, err error) {
	src, err := f.created(from)
	if err != nil {
		return 0, 0, err
	}
	dst, err := f.created(to)
	if err != nil {
		return 0, 0, err
	}
	out, rem, err = quote(src, dst, amount)
	if err != nil {
		return 0, 0, err
	}
	if !f.CanWrap(to, out) {
		return 0, 0, ErrSupplyOverflow
	}
	if err := src.ledger.Burn(owner, amount-rem); err != nil {
		return 0, 0, err
	}
	if err := dst.ledger.Mint(owner, out); err != nil {
		return 0, 0, err
	}
	return out, rem, nil
}

// WrappedValue sums every unit supply times its factor, in base units.
func (f *Family) WrappedValue() *u256.Uint {
	sum := u256.Zero()
	for _, u := range f.units {
		if u.Supply() == 0 {
			continue
		}
		v := new(u256.Uint).Mul(u256.NewUint(uint64(u.Supply())), u.factor)
		sum = new(u256.Uint).Add(sum, v)
	}
	return sum
}

// CheckInvariant reports whether the units are exactly backed: the wrapped
// value equals the escrow, and the wrapped value plus the free uint256
// balances equal minted minus burned. It walks every balance, so keep it out
// of hot paths.
func (f *Family) CheckInvariant() bool {
	wrapped := f.WrappedValue()
	if !wrapped.Eq(f.base.Locked()) {
		return false
	}
	total := new(u256.Uint).Add(wrapped, f.base.SumBalances())
	return total.Eq(f.base.TotalSupply())
}

func (f *Family) created(symbol string) (*Unit, error) {
	u, err := f.Unit(symbol)
	if err != nil {
		return nil, err
	}
	if u.token == nil {
		return nil, ErrNotCreated
	}
	return u, nil
}

func alnum(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func pow10(n int) *u256.Uint {
	r := u256.One()
	ten := u256.NewUint(10)
	for i := 0; i < n; i++ {
		r = new(u256.Uint).Mul(r, ten)
	}
	return r
}

func pow10i64(n int) (int64, bool) {
	if n > 18 {
		return 0, false
	}
	r := int64(1)
	for i := 0; i < n; i++ {
		r *= 10
	}
	return r, true
}
