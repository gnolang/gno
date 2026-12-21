package u256units

import (
	"strings"
	"testing"

	u256 "gno.land/p/gnoswap/uint256/v1"
	"gno.land/p/nt/markdown/sanitize/v0"
	"gno.land/p/nt/testutils/v0"
	"gno.land/r/nt/grc20reg/v0"
)

// testing.SetRealm sets the caller for the frame that calls it, so each test
// calls it inline before every cross(cur) call rather than through a helper.

func mustPanic(t *testing.T, what string, fn func()) {
	t.Helper()
	if r := revive(fn); r == nil {
		t.Fatalf("%s: expected a panic", what)
	}
}

func mustHold(t *testing.T) {
	t.Helper()
	if !CheckInvariant() {
		t.Fatalf("invariant broken")
	}
}

func TestFaucetOncePerAddress(cur realm, t *testing.T) {
	alice := testutils.TestAddress("faucet-alice")
	testing.SetRealm(testing.NewUserRealm(alice))
	Faucet(cross(cur))
	if got := BalanceOf(alice); got != FaucetAmount {
		t.Fatalf("balance after claim: got %s", got)
	}
	mustPanic(t, "second claim", func() { Faucet(cross(cur)) })
	if got := BalanceOf(alice); got != FaucetAmount {
		t.Fatalf("second claim changed the balance: %s", got)
	}
	mustHold(t)
}

func TestFaucetTotalCap(cur realm, t *testing.T) {
	saved := claims
	claims = MaxClaims
	defer func() { claims = saved }()
	bob := testutils.TestAddress("faucet-bob")
	testing.SetRealm(testing.NewUserRealm(bob))
	mustPanic(t, "claim past the cap", func() { Faucet(cross(cur)) })
	if got := BalanceOf(bob); got != "0" {
		t.Fatalf("refused claim minted %s", got)
	}
}

func TestWrapConvertUnwrapTransfer(cur realm, t *testing.T) {
	carol := testutils.TestAddress("flow-carol")
	dave := testutils.TestAddress("flow-dave")
	testing.SetRealm(testing.NewUserRealm(carol))
	Faucet(cross(cur))

	Wrap(cross(cur), "mDEMO", 1000)
	mustHold(t)
	Wrap(cross(cur), "uDEMO", 400000)
	mustHold(t)
	if got := BalanceOf(carol); got != "100000000000000000" {
		t.Fatalf("uint256 left after wraps: %s", got)
	}

	out, rem := Convert(cross(cur), "uDEMO", "mDEMO", 1234)
	if out != 1 || rem != 234 {
		t.Fatalf("convert: got %d, %d", out, rem)
	}
	mustHold(t)
	if UnitBalanceOf("mDEMO", carol) != 1001 || UnitBalanceOf("uDEMO", carol) != 399000 {
		t.Fatalf("balances after convert: %d mDEMO, %d uDEMO",
			UnitBalanceOf("mDEMO", carol), UnitBalanceOf("uDEMO", carol))
	}

	Unwrap(cross(cur), "mDEMO", 1)
	mustHold(t)
	if got := BalanceOf(carol); got != "101000000000000000" {
		t.Fatalf("uint256 after unwrap: %s", got)
	}

	TransferUnit(cross(cur), "uDEMO", dave, 5)
	Transfer(cross(cur), dave, "1000")
	mustHold(t)
	if UnitBalanceOf("uDEMO", dave) != 5 || BalanceOf(dave) != "1000" {
		t.Fatalf("dave: %d uDEMO, %s base units", UnitBalanceOf("uDEMO", dave), BalanceOf(dave))
	}

	// The unit token is registered under this realm's path.
	if tok := grc20reg.Get("gno.land/r/docs/u256units.uDEMO"); tok == nil || tok.TotalSupply() != 399000 {
		t.Fatalf("uDEMO not registered with the expected supply")
	}
}

func TestRefusals(cur realm, t *testing.T) {
	erin := testutils.TestAddress("refuse-erin")
	testing.SetRealm(testing.NewUserRealm(erin))
	Faucet(cross(cur))

	mustPanic(t, "unknown unit", func() { Wrap(cross(cur), "kDEMO", 1) })
	mustPanic(t, "wrap more than the balance", func() { Wrap(cross(cur), "DEMO", 2) })
	mustPanic(t, "zero amount", func() { Wrap(cross(cur), "mDEMO", 0) })
	mustPanic(t, "unwrap without units", func() { Unwrap(cross(cur), "nDEMO", 1) })
	mustPanic(t, "transfer more than the balance", func() { Transfer(cross(cur), erin, "1500000000000000001") })
	mustPanic(t, "malformed amount", func() { Transfer(cross(cur), erin, "1e18") })
	if got := BalanceOf(erin); got != FaucetAmount {
		t.Fatalf("a refused call changed the balance: %s", got)
	}
	mustHold(t)
}

// Each claim fits aDEMO's int64 supply on its own (1.5e18 aDEMO), but the
// seventh pushes the total past 9.22e18 and is refused before any state
// changes.
func TestUnitSupplyOverflowRefused(cur realm, t *testing.T) {
	for i := 0; i < 7; i++ {
		addr := testutils.TestAddress("overflow-" + string(rune('a'+i)))
		testing.SetRealm(testing.NewUserRealm(addr))
		Faucet(cross(cur))
		if i < 6 {
			Wrap(cross(cur), "aDEMO", 1500000000000000000)
			continue
		}
		mustPanic(t, "seventh wrap", func() { Wrap(cross(cur), "aDEMO", 1500000000000000000) })
		if got := BalanceOf(addr); got != FaucetAmount {
			t.Fatalf("refused wrap moved value: %s", got)
		}
	}
	mustHold(t)
}

func TestRenderHome(t *testing.T) {
	out := Render("")
	for _, want := range []string{
		"# uint256 units: a demo token with no value",
		"use denom conversions",
		"PHILOSOPHY.md",
		"| mDEMO | mETH, milli-ether | 1000000000000000 |",
		"$help&func=Faucet",
		"$help&func=Convert",
		"pr6608_u256_unit_wrappers.md",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("home page misses %q", want)
		}
	}
}

func TestRenderBalanceEscapesBadAddress(t *testing.T) {
	bad := "x`y[z](javascript:alert(1))"
	out := Render("balance/" + bad)
	if !strings.Contains(out, sanitize.InlineCode(bad)) {
		t.Fatalf("bad address not rendered in a safe code span: %s", out)
	}
}

func TestHuman(t *testing.T) {
	for in, want := range map[string]string{
		"0":                    "0",
		"1":                    "0.000000000000000001",
		"1500000000000000000":  "1.5",
		"20000000000000000000": "20",
	} {
		if got := human(u256.MustFromDecimal(in)); got != want {
			t.Errorf("human(%s) = %s, want %s", in, got, want)
		}
	}
}
