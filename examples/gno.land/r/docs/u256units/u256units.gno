// Package u256units is the r/docs example of a uint256 token owner built on
// gno.land/p/nt/units/v0, the model an IBC bridge or any realm that receives
// uint256 amounts can copy.
//
// The realm owns one 18-decimal demo denom, DEMO, which has no value: anyone
// can claim 1.5 DEMO once from the faucet. Balances are uint256 inside the
// realm; Wrap turns them into plain int64 grc20 tokens, one per SI unit (DEMO,
// mDEMO, uDEMO, ... aDEMO, the counterparts of ETH, mETH, uETH, ... wei), which
// the rest of gno handles like any grc20 v0 token. Each unit token is created
// on first use and registered in r/nt/grc20reg under this realm's path, for
// example gno.land/r/docs/u256units.mDEMO.
//
// The design is in gno.land/adr/pr6608_u256_unit_wrappers.md.
package u256units

import (
	"strconv"
	"strings"

	u256 "gno.land/p/gnoswap/uint256/v1"
	"gno.land/p/moul/txlink/v0"
	"gno.land/p/nt/avl/v0"
	"gno.land/p/nt/markdown/sanitize/v0"
	"gno.land/p/nt/units/v0"
	"gno.land/r/nt/grc20reg/v0"
)

const (
	// Name says what the token is worth: nothing.
	Name     = "Demo uint256 token, no value"
	Symbol   = "DEMO"
	Decimals = 18

	// FaucetAmount is what one claim mints, in base units: 1.5 DEMO. Seven
	// claims already hold more base units than an int64 can count.
	FaucetAmount = "1500000000000000000"
	// MaxClaims caps the faucet in total, on top of one claim per address,
	// so the demo supply stays bounded.
	MaxClaims = 10000
)

// pkgPath keys this realm's unit tokens in grc20reg. The txlinks name it
// explicitly so they point here whichever realm calls Render.
const pkgPath = "gno.land/r/docs/u256units"

var self = txlink.Realm(pkgPath)

var (
	// demo stays unexported and is never returned: anyone holding a
	// *units.Family can mint.
	demo    *units.Family
	claimed avl.Tree // address string -> true
	claims  int
)

func init() {
	f, err := units.NewFamily(Name, Symbol, Decimals, "")
	check(err)
	demo = f
}

// Faucet mints FaucetAmount uint256 base units to the caller, once per
// address and at most MaxClaims times in total.
func Faucet(cur realm) {
	caller := cur.Previous().Address()
	if claimed.Has(caller.String()) {
		panic("u256units: faucet already claimed by this address")
	}
	if claims >= MaxClaims {
		panic("u256units: faucet is empty")
	}
	check(demo.Mint(caller, u256.MustFromDecimal(FaucetAmount)))
	claimed.Set(caller.String(), true)
	claims++
}

// Wrap locks the caller's uint256 base units and mints amount of the unit
// token to the caller. The unit token is created and registered on first use.
func Wrap(cur realm, unit string, amount int64) {
	ensure(cur, unit)
	check(demo.Wrap(cur.Previous().Address(), unit, amount))
}

// Unwrap burns amount of the caller's unit token and unlocks its value back
// to the caller's uint256 balance.
func Unwrap(cur realm, unit string, amount int64) {
	check(demo.Unwrap(cur.Previous().Address(), unit, amount))
}

// Convert moves value between two units of the caller at the exact rate. A
// coarser target floors: the remainder stays in the source unit. It returns
// the target units minted and the source units left behind.
func Convert(cur realm, from, to string, amount int64) (int64, int64) {
	ensure(cur, to)
	out, rem, err := demo.Convert(cur.Previous().Address(), from, to, amount)
	check(err)
	return out, rem
}

// TransferUnit sends amount of the caller's unit token to to. Once
// registered, the unit token can also be moved through r/nt/grc20reg.
func TransferUnit(cur realm, unit string, to address, amount int64) {
	check(demo.TransferUnit(unit, cur.Previous().Address(), to, amount))
}

// Transfer sends amount free uint256 base units, a decimal string, from the
// caller to to.
func Transfer(cur realm, to address, amount string) {
	v, err := u256.FromDecimal(amount)
	check(err)
	check(demo.Transfer(cur.Previous().Address(), to, v))
}

// BalanceOf returns addr's free uint256 balance in base units, as a decimal
// string.
func BalanceOf(addr address) string { return demo.BalanceOf(addr).Dec() }

// UnitBalanceOf returns addr's balance of a unit token, 0 before the token
// exists.
func UnitBalanceOf(unit string, addr address) int64 {
	u, err := demo.Unit(unit)
	check(err)
	if u.Token() == nil {
		return 0
	}
	return u.Token().BalanceOf(addr)
}

// CheckInvariant reports whether every unit token is exactly backed by the
// uint256 escrow, and escrow plus free balances equal the minted supply.
func CheckInvariant() bool { return demo.CheckInvariant() }

// Claims returns how many faucet claims were made.
func Claims() int { return claims }

func ensure(cur realm, unit string) {
	tok, created, err := demo.Ensure(unit, cur)
	check(err)
	if created {
		grc20reg.Register(cross(cur), tok, "")
	}
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}

// Render shows the home page, or one address's balances on
// "balance/<address>".
func Render(path string) string {
	if strings.HasPrefix(path, "balance/") {
		return renderBalance(strings.TrimPrefix(path, "balance/"))
	}
	if path == "invariant" {
		return renderInvariant()
	}
	return renderHome()
}

// like names the Ethereum unit each DEMO unit stands in for.
var like = map[int]string{
	0:  "ETH",
	3:  "mETH, milli-ether",
	6:  "uETH, micro-ether",
	9:  "nETH, gwei",
	12: "pETH",
	15: "fETH",
	18: "aETH, wei",
}

func renderHome() string {
	var b strings.Builder
	b.WriteString("# uint256 units: a demo token with no value\n\n")
	b.WriteString("This realm owns **" + Symbol + "**, an 18-decimal token with **no value**, " +
		"and plays the role of an IBC bridge: uint256 stays at the edge, inside the realm that " +
		"owns the token, and the rest of gno gets plain int64 grc20 tokens, one per SI unit, " +
		"at an exact fixed rate. It embeds [p/nt/units](/p/nt/units/v0) exactly as a bridge would.\n\n")
	b.WriteString("> Int64 is sufficiently large to handle human numbers; for everything else, use denom conversions.\n>\n" +
		"> [PHILOSOPHY.md, Token Philosophy](https://github.com/gnolang/gno/blob/master/PHILOSOPHY.md#token-philosophy)\n\n")
	b.WriteString("An 18-decimal token overflows int64 at about 9.22 tokens in base units. " +
		"Counted in mDEMO, an int64 holds 9.2e15 tokens; in uDEMO, 9.2e12.\n\n")

	b.WriteString("## Units\n\n")
	b.WriteString("Each unit token has 0 grc20 decimals: one atom of mDEMO is one milli-DEMO.\n\n")
	b.WriteString("| Unit | Like | Base units per unit | Supply | grc20reg key |\n")
	b.WriteString("|---|---|---|---|---|\n")
	for _, u := range demo.Units() {
		key := "created on first Wrap"
		if u.Token() != nil {
			key = "`" + grc20regKey(u.TokenSymbol()) + "`"
		}
		b.WriteString("| " + u.Symbol() + " | " + like[u.Exp()] + " | " + u.Factor().Dec() +
			" | " + strconv.FormatInt(u.Supply(), 10) + " | " + key + " |\n")
	}

	total := demo.TotalSupply()
	locked := demo.Locked()
	free := new(u256.Uint).Sub(total, locked) // locked <= total, checked by the invariant
	b.WriteString("\n## Totals\n\n")
	b.WriteString("- Minted: " + human(total) + " " + Symbol + " (" + total.Dec() + " base units)\n")
	b.WriteString("- Locked behind unit tokens: " + human(locked) + " " + Symbol + "\n")
	b.WriteString("- Free uint256 balances: " + human(free) + " " + Symbol + "\n")
	b.WriteString("- uint256 accounts: " + strconv.Itoa(demo.Accounts()) + "\n")
	b.WriteString("- Faucet claims: " + strconv.Itoa(claims) + " of " + strconv.Itoa(MaxClaims) + "\n\n")

	b.WriteString("## Invariant\n\n")
	b.WriteString("[Check it](" + "/r/docs/u256units:invariant" + "): it walks every uint256 holder, " +
		"so it has its own page.\n\n")

	b.WriteString("## Try it\n\n")
	b.WriteString("1. [Claim 1.5 " + Symbol + "](" + self.Call("Faucet") + "), once per address.\n")
	b.WriteString("2. [Wrap 1000 mDEMO](" + self.Call("Wrap", "unit", "mDEMO", "amount", "1000") +
		"): locks 1 " + Symbol + " of your uint256 balance.\n")
	b.WriteString("3. [Wrap 400000 uDEMO](" + self.Call("Wrap", "unit", "uDEMO", "amount", "400000") + ").\n")
	b.WriteString("4. [Convert 1234 uDEMO to mDEMO](" + self.Call("Convert", "from", "uDEMO", "to", "mDEMO", "amount", "1234") +
		"): you get 1 mDEMO, the 234 uDEMO left stay.\n")
	b.WriteString("5. [Unwrap 1 mDEMO](" + self.Call("Unwrap", "unit", "mDEMO", "amount", "1") + ") back to uint256.\n")
	b.WriteString("6. [Send uDEMO](" + self.Call("TransferUnit", "unit", "uDEMO", "to", "", "amount", "5") +
		") or [send uint256 base units](" + self.Call("Transfer", "to", "", "amount", "1000") + ").\n")
	b.WriteString("7. See one address: `/r/docs/u256units:balance/<address>`.\n\n")

	b.WriteString("## How it is built\n\n")
	b.WriteString("The realm keeps one `*units.Family` in an unexported variable and never returns it. " +
		"Every entry point acts for `cur.Previous().Address()` only. A unit token is created on " +
		"first use and registered by the realm itself, since a p/ package cannot cross:\n\n")
	b.WriteString("```go\nfunc ensure(cur realm, unit string) {\n" +
		"\ttok, created, err := demo.Ensure(unit, cur)\n\tcheck(err)\n" +
		"\tif created {\n\t\tgrc20reg.Register(cross(cur), tok, \"\")\n\t}\n}\n```\n\n")
	b.WriteString("Design and costs: [ADR pr6608](https://github.com/gnolang/gno/blob/master/gno.land/adr/pr6608_u256_unit_wrappers.md).\n")
	return b.String()
}

// renderInvariant walks every holder, so it is kept off the home page.
func renderInvariant() string {
	if demo.CheckInvariant() {
		return "# Invariant\n\nHolds: the unit supplies times their rates equal the escrow, " +
			"and the escrow plus the free balances equal the minted supply.\n"
	}
	return "# Invariant\n\n**Broken**: the unit tokens are not exactly backed. This is a bug.\n"
}

func renderBalance(s string) string {
	addr := address(s)
	if !addr.IsValid() {
		return "# Balance\n\nInvalid address: " + sanitize.InlineCode(s) + "\n"
	}
	var b strings.Builder
	b.WriteString("# Balance of " + addr.String() + "\n\n")
	free := demo.BalanceOf(addr)
	value := free.Clone()
	b.WriteString("| Holding | Amount | Value in " + Symbol + " |\n|---|---|---|\n")
	b.WriteString("| uint256 base units | " + free.Dec() + " | " + human(free) + " |\n")
	for _, u := range demo.Units() {
		tok := u.Token()
		if tok == nil {
			continue
		}
		n := tok.BalanceOf(addr)
		if n == 0 {
			continue
		}
		v, _ := u.BaseValue(n)
		value = new(u256.Uint).Add(value, v)
		b.WriteString("| " + u.Symbol() + " | " + strconv.FormatInt(n, 10) + " | " + human(v) + " |\n")
	}
	b.WriteString("\nTotal: " + human(value) + " " + Symbol + ".\n\n[Back](/r/docs/u256units)\n")
	return b.String()
}

func grc20regKey(tokenSymbol string) string {
	return pkgPath + "." + tokenSymbol
}

// human formats base units as a decimal DEMO amount: 1500000000000000000 is
// "1.5".
func human(v *u256.Uint) string {
	s := v.Dec()
	for len(s) <= Decimals {
		s = "0" + s
	}
	whole, frac := s[:len(s)-Decimals], strings.TrimRight(s[len(s)-Decimals:], "0")
	if frac == "" {
		return whole
	}
	return whole + "." + frac
}
