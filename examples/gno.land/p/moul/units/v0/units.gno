// Package units derives int64 grc20 unit tokens from a uint256 denom.
//
// A denom with D decimals (ETH has 18, BTC has 8) gets one unit every three
// decimals, from G (1e9 whole tokens) down to the finest SI step that is still
// a whole number of base units. Each unit is named with an SI prefix on the
// symbol: GETH, METH, kETH, ETH, mETH, uETH, nETH, pETH, fETH, aETH.
//
// A unit token counts its own unit: one atom of mETH is one milli-ether, so
// its grc20 decimals are 0 and the number a wallet shows is the number of
// mETH. A unit at exponent e (decimals kept of the whole token, e = 3 for
// milli, e = -3 for kilo) is worth 10^(D-e) base units.
//
// Conversions are exact at a fixed rate:
//
//   - Wrap locks amount x 10^(D-e) uint256 base units and mints amount units.
//   - Unwrap burns units and unlocks their base value.
//   - Convert moves value from one unit to another, floors, and leaves the
//     remainder in the source unit.
//
// Nothing ever lets a unit's int64 supply overflow: a Wrap or Convert that
// would is refused before any state changes.
//
// The unit grc20 tokens must be created by the realm that stores the Family,
// since grc20.NewToken binds a token to its creating realm; the realm then
// hands them over with Attach. Like u256ledger, a Family has no authority
// model: only the storing realm may call its mutating methods.
package units

import (
	"errors"
	"math"

	"gno.land/p/moul/u256ledger/v0"
	"gno.land/p/nt/grc20/v0"
	u256 "gno.land/p/onbloc/uint256/v0"
)

const (
	// MinExp is the biggest unit, G: 1e9 whole tokens.
	MinExp = -9
	// MaxDecimals bounds D so that every unit has an SI prefix (q, 1e-30).
	MaxDecimals = 30
	// MaxSymbolLen leaves room for a one-letter prefix within grc20's 11.
	MaxSymbolLen = grc20.MaxSymbolLen - 1
)

var (
	ErrInvalidDecimals = errors.New("units: decimals out of range")
	ErrInvalidSymbol   = errors.New("units: invalid symbol")
	ErrInvalidName     = errors.New("units: invalid name")
	ErrUnknownUnit     = errors.New("units: unknown unit")
	ErrNotAttached     = errors.New("units: unit token not attached")
	ErrAlreadyAttached = errors.New("units: unit token already attached")
	ErrTokenMismatch   = errors.New("units: token does not match unit")
	ErrInvalidAmount   = errors.New("units: amount must be positive")
	ErrSupplyOverflow  = errors.New("units: unit supply would overflow int64")
	ErrBaseOverflow    = errors.New("units: base amount overflows uint256")
	ErrSameUnit        = errors.New("units: source and target unit are the same")
	ErrBelowUnit       = errors.New("units: amount is below one target unit")
)

var prefixes = map[int]string{
	-9: "G", -6: "M", -3: "k", 0: "",
	3: "m", 6: "u", 9: "n", 12: "p", 15: "f", 18: "a", 21: "z", 24: "y", 27: "r", 30: "q",
}

// Unit is one int64 representation of a denom.
type Unit struct {
	symbol string
	exp    int
	factor *u256.Uint // 10^(D-exp) base units per unit
	token  *grc20.Token
	ledger *grc20.PrivateLedger
}

// Symbol returns the unit symbol, for example "mETH".
func (u *Unit) Symbol() string { return u.symbol }

// Exp returns the decimals of the whole token this unit keeps: 3 for milli.
func (u *Unit) Exp() int { return u.exp }

// Factor returns a copy of the base units per unit.
func (u *Unit) Factor() *u256.Uint { return u.factor.Clone() }

// Token returns the attached grc20 token, or nil before Attach.
func (u *Unit) Token() *grc20.Token { return u.token }

// Supply returns the unit's int64 supply, 0 before Attach.
func (u *Unit) Supply() int64 {
	if u.token == nil {
		return 0
	}
	return u.token.TotalSupply()
}

// Family is a denom: its uint256 ledger and its derived units.
type Family struct {
	name     string
	symbol   string
	decimals int
	base     *u256ledger.Ledger
	units    []*Unit // biggest first
}

// NewFamily validates the denom and derives its units. Units have no token
// until Attach.
func NewFamily(name, symbol string, decimals int) (*Family, error) {
	// Unit token names are name + " (" + unit symbol + ")".
	if name == "" || len(name) > grc20.MaxNameLen-grc20.MaxSymbolLen-3 {
		return nil, ErrInvalidName
	}
	for _, c := range name {
		if c < 0x20 || c == 0x7f {
			return nil, ErrInvalidName
		}
	}
	if !validSymbol(symbol) {
		return nil, ErrInvalidSymbol
	}
	if decimals < 0 || decimals > MaxDecimals {
		return nil, ErrInvalidDecimals
	}
	f := &Family{name: name, symbol: symbol, decimals: decimals, base: u256ledger.New()}
	for exp := MinExp; exp <= decimals; exp += 3 {
		f.units = append(f.units, &Unit{
			symbol: prefixes[exp] + symbol,
			exp:    exp,
			factor: pow10(decimals - exp),
		})
	}
	return f, nil
}

// UnitSymbols lists the unit symbols a denom would get, biggest first,
// without building it. Registries use it to reserve symbols.
func UnitSymbols(symbol string, decimals int) []string {
	var out []string
	for exp := MinExp; exp <= decimals && exp <= MaxDecimals; exp += 3 {
		out = append(out, prefixes[exp]+symbol)
	}
	return out
}

func (f *Family) Name() string   { return f.name }
func (f *Family) Symbol() string { return f.symbol }
func (f *Family) Decimals() int  { return f.decimals }
func (f *Family) Units() []*Unit { return f.units }
func (f *Family) UnitName(u *Unit) string {
	return f.name + " (" + u.symbol + ")"
}

// Base returns the uint256 ledger. Only the storing realm should ever see it.
func (f *Family) Base() *u256ledger.Ledger { return f.base }

// UnitLedger returns the grc20 ledger of an attached unit, nil otherwise.
// Only the storing realm should ever see it.
func (f *Family) UnitLedger(symbol string) *grc20.PrivateLedger {
	u, err := f.Unit(symbol)
	if err != nil {
		return nil
	}
	return u.ledger
}

// Unit finds a unit by symbol.
func (f *Family) Unit(symbol string) (*Unit, error) {
	for _, u := range f.units {
		if u.symbol == symbol {
			return u, nil
		}
	}
	return nil, ErrUnknownUnit
}

// Attach hands a freshly created grc20 token to its unit. The token must
// carry the unit symbol, 0 decimals and an empty supply.
func (f *Family) Attach(symbol string, tok *grc20.Token, led *grc20.PrivateLedger) error {
	u, err := f.Unit(symbol)
	if err != nil {
		return err
	}
	if u.token != nil {
		return ErrAlreadyAttached
	}
	if tok == nil || led == nil || tok.GetSymbol() != symbol || tok.GetDecimals() != 0 || tok.TotalSupply() != 0 {
		return ErrTokenMismatch
	}
	u.token, u.ledger = tok, led
	return nil
}

// BaseValue returns amount units in base units, refusing a uint256 overflow.
func (u *Unit) BaseValue(amount int64) (*u256.Uint, error) {
	if amount <= 0 {
		return nil, ErrInvalidAmount
	}
	v, overflow := new(u256.Uint).MulOverflow(u256.NewUint(uint64(amount)), u.factor)
	if overflow {
		return nil, ErrBaseOverflow
	}
	return v, nil
}

// Wrap locks owner's base units and mints amount of the unit to owner.
func (f *Family) Wrap(owner address, symbol string, amount int64) error {
	u, err := f.attached(symbol)
	if err != nil {
		return err
	}
	v, err := u.BaseValue(amount)
	if err != nil {
		return err
	}
	if !canMint(u, amount) {
		return ErrSupplyOverflow
	}
	if err := f.base.Lock(owner, v); err != nil {
		return err
	}
	return u.ledger.Mint(owner, amount)
}

// Unwrap burns amount of the unit from owner and unlocks its base value.
func (f *Family) Unwrap(owner address, symbol string, amount int64) error {
	u, err := f.attached(symbol)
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
	src, err := f.attached(from)
	if err != nil {
		return 0, 0, err
	}
	dst, err := f.attached(to)
	if err != nil {
		return 0, 0, err
	}
	out, rem, err = quote(src, dst, amount)
	if err != nil {
		return 0, 0, err
	}
	if !canMint(dst, out) {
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
		if u.token == nil || u.token.TotalSupply() == 0 {
			continue
		}
		v := new(u256.Uint).Mul(u256.NewUint(uint64(u.token.TotalSupply())), u.factor)
		sum = new(u256.Uint).Add(sum, v)
	}
	return sum
}

// CheckInvariant reports whether the units are exactly backed: the wrapped
// value equals the escrow, and the free balances plus the escrow equal
// minted minus burned. It walks every balance, so keep it out of hot paths.
func (f *Family) CheckInvariant() bool {
	if !f.WrappedValue().Eq(f.base.Locked()) {
		return false
	}
	total := new(u256.Uint).Add(f.WrappedValue(), f.base.SumBalances())
	return total.Eq(f.base.TotalSupply())
}

func (f *Family) attached(symbol string) (*Unit, error) {
	u, err := f.Unit(symbol)
	if err != nil {
		return nil, err
	}
	if u.token == nil {
		return nil, ErrNotAttached
	}
	return u, nil
}

func canMint(u *Unit, amount int64) bool {
	return amount <= math.MaxInt64-u.token.TotalSupply()
}

func validSymbol(s string) bool {
	if s == "" || len(s) > MaxSymbolLen {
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
