package components

import (
	"math"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/std"
)

// Gas is written in the unit its rounded value reads best in: 999,600 is
// 1.0 M, never "1000 k".
func TestFormatGas(t *testing.T) {
	t.Parallel()

	for in, want := range map[int64]string{
		0: "0", 950: "950", 50_000: "50 k", 999_600: "1.0 M", 1_900_000: "1.9 M",
		9_960_000: "10 M", 154_000_000: "154 M", 999_600_000: "1.0 bn", 76_040_000_000: "76.0 bn",
	} {
		if got := FormatGas(in); got != want {
			t.Errorf("FormatGas(%d) = %q, want %q", in, got, want)
		}
	}
}

// The fee is TxGasWanted at the price times the headroom, rounded up, in the
// price's denom; a price that cannot be used falls back and says so.
func TestNewTxGas(t *testing.T) {
	t.Parallel()

	price := func(amount, gas int64, denom string) std.GasPrice {
		return std.GasPrice{Gas: gas, Price: std.Coin{Denom: denom, Amount: amount}}
	}
	for name, tc := range map[string]struct {
		price     std.GasPrice
		fee       string
		estimated bool
	}{
		"chain default":        {price(1, 1000, "ugnot"), "30000ugnot", false},
		"rounds up":            {price(1, 700, "ugnot"), "42858ugnot", false}, // 42,857.14
		"at the cap":           {price(1, 30, "ugnot"), "1000000ugnot", false},
		"capped":               {price(1, 29, "ugnot"), "1000000ugnot", false},
		"34ugnot, capped":      {price(34, 1000, "ugnot"), "1000000ugnot", false},
		"gas alone at the cap": {price(100, 1000, "ugnot"), "1000000ugnot", false},
		"gas alone over it":    {price(101, 1000, "ugnot"), "30000ugnot", true},
		"other denom, no cap":  {price(1000, 1, "foo"), "30000000000foo", false},
		"risen price":          {price(3, 1000, "ugnot"), "90000ugnot", false},
		"other denom":          {price(2, 1000, "foo"), "60000foo", false},
		"huge gas, cheap":      {price(1, math.MaxInt64, "ugnot"), "1ugnot", false},
		"zero value":           {std.GasPrice{}, "30000ugnot", true},
		"zero amount":          {price(0, 1000, "ugnot"), "30000ugnot", true},
		"zero gas":             {price(1, 0, "ugnot"), "30000ugnot", true},
		"negative gas":         {price(1, -1000, "ugnot"), "30000ugnot", true},
		"invalid denom":        {price(1, 1000, "u gnot"), "30000ugnot", true},
		"fee overflows":        {price(math.MaxInt64, 1, "ugnot"), "30000ugnot", true},
	} {
		got := NewTxGas(tc.price, GasUse{})
		if got.Secure.Fee.String() != tc.fee || got.Estimated != tc.estimated || got.Secure.Wanted != TxGasWanted || got.Fast != got.Secure {
			t.Errorf("%s: NewTxGas(%v) = %+v, want fee %s, estimated %v", name, tc.price, got, tc.fee, tc.estimated)
		}
		if tc.estimated && got.Price != FallbackGasPrice {
			t.Errorf("%s: price %v, want the fallback", name, got.Price)
		}
	}

	// A fee capped at 1 GNOT says so, as it no longer covers a rise times 3;
	// one that lands on 1 GNOT exactly still does.
	for p, capped := range map[std.GasPrice]bool{
		price(1, 30, "ugnot"): false, price(1, 29, "ugnot"): true, price(100, 1000, "ugnot"): true, price(1, 1000, "ugnot"): false,
	} {
		if got := NewTxGas(p, GasUse{}); got.Secure.Capped != capped || got.Fast.Capped != capped {
			t.Errorf("NewTxGas(%v) = %+v, want capped %v", p, got, capped)
		}
	}

	// A price read but too high is kept for the note; an unusable one is not.
	for p, tooHigh := range map[std.GasPrice]std.GasPrice{
		price(101, 1000, "ugnot"): price(101, 1000, "ugnot"), price(math.MaxInt64, 1, "ugnot"): price(math.MaxInt64, 1, "ugnot"),
		{}: {}, price(0, 1000, "ugnot"): {}, price(1, 1000, "u gnot"): {}, price(1, 1000, "ugnot"): {},
	} {
		if got := NewTxGas(p, GasUse{}); got.TooHigh != tooHigh {
			t.Errorf("NewTxGas(%v).TooHigh = %v, want %v", p, got.TooHigh, tooHigh)
		}
	}
}

// Three recent calls or more size the gas at twice a call's, rounded up to
// 100 k, at least 1 M and at most what 1 GNOT pays for, up to 1,000 M: the
// fast-mode gas lowered from the most one used, both modes raised from the
// median one's, as running short in secure mode means signing again and a
// raise costs real fees. A size of TxGasWanted keeps it and says nothing
// about the calls.
func TestNewTxGasFromUse(t *testing.T) {
	t.Parallel()

	use := func(most, median int64, calls int) GasUse { return GasUse{Max: most, Median: median, Calls: calls} }
	ugnot := func(wanted, fee int64) GasFee { return GasFee{Wanted: wanted, Fee: std.NewCoin("ugnot", fee)} }
	capped := func(wanted int64) GasFee {
		return GasFee{Wanted: wanted, Fee: std.NewCoin("ugnot", 1_000_000), Capped: true}
	}
	base := ugnot(TxGasWanted, 30_000)
	for name, tc := range map[string]struct {
		use          GasUse
		secure, fast GasFee
		used         bool
	}{
		"none":                  {GasUse{}, base, base, false},
		"too few":               {use(1_380_000, 1_380_000, 2), base, base, false},
		"twice the most":        {use(1_380_000, 1_000_000, 3), base, ugnot(2_800_000, 8_400), true},
		"rounds up":             {use(1_234_567, 1_000_000, 20), base, ugnot(2_500_000, 7_500), true},
		"floor":                 {use(100_000, 100_000, 5), base, ugnot(1_000_000, 3_000), true},
		"below the ceiling":     {use(4_950_000, 4_000_000, 5), base, ugnot(9_900_000, 29_700), true},
		"rounds to the ceiling": {use(4_950_001, 4_000_000, 5), base, base, false},
		// A GovDAO vote on mainnet, valopers.Register on onyx.
		"raises both":    {use(18_800_000, 17_000_000, 13), ugnot(34_000_000, 102_000), ugnot(34_000_000, 102_000), true},
		"raises further": {use(83_000_000, 80_000_000, 20), ugnot(160_000_000, 480_000), ugnot(160_000_000, 480_000), true},
		// Two GovDAO votes on onyx: too few to size either way.
		"too few to raise": {use(16_920_000, 16_000_000, 2), base, base, false},
		// One costly call among cheap ones raises no one's fee (#6425 review).
		"one costly call":   {use(400_000_000, 1_000_000, 3), base, base, false},
		"light median":      {use(18_800_000, 5_000_000, 13), base, base, false},
		"just heavy enough": {use(18_800_000, 5_000_001, 13), ugnot(10_100_000, 30_300), ugnot(10_100_000, 30_300), true},
		// At most the old hardcoded gas and fee, whatever the indexer says.
		"at the old gas": {use(math.MaxInt64, math.MaxInt64, 20), capped(1_000_000_000), capped(1_000_000_000), true},
		"capped":         {use(400_000_000, 200_000_000, 20), capped(400_000_000), capped(400_000_000), true},
	} {
		want := TxGas{Secure: tc.secure, Fast: tc.fast, Price: FallbackGasPrice, PerKGas: std.NewCoin("ugnot", 3)}
		if tc.used {
			want.Used = tc.use
		}
		if got := NewTxGas(FallbackGasPrice, tc.use); got != want {
			t.Errorf("%s: NewTxGas(%+v) = %+v, want %+v", name, tc.use, got, want)
		}
	}

	// At a higher price, 1 GNOT pays for less gas: the raise stops there,
	// at a fee capped at 1 GNOT that still pays the gas.
	high := std.GasPrice{Gas: 1_000, Price: std.NewCoin("ugnot", 34)}
	raised := NewTxGas(high, use(83_000_000, 80_000_000, 20))
	if raised.Secure.Wanted != 29_400_000 || raised.Secure.Fee.Amount != 1_000_000 || raised.Fast != raised.Secure {
		t.Errorf("high price: %+v, want 29.4 M gas for 1 GNOT in both modes", raised)
	}

	// Another denom has no 1 GNOT cap: a measure lowers the fast-mode gas
	// but never raises either mode.
	foo := std.GasPrice{Gas: 1, Price: std.NewCoin("foo", 100_000_000_000)}
	if got := NewTxGas(foo, use(500_000_000, 500_000_000, 20)); got.Secure.Wanted != TxGasWanted || got.Fast.Wanted != TxGasWanted || got.Secure.Fee.IsZero() {
		t.Errorf("other denom: %+v, want 10 M in both modes and a fee", got)
	}

	// A price whose gas alone costs more than 1 GNOT falls back for both
	// modes, so a page shows one price and no fee above the secure one.
	steep := std.GasPrice{Gas: 9, Price: std.NewCoin("ugnot", 1)}
	want := TxGas{Secure: base, Fast: ugnot(2_800_000, 8_400), Price: FallbackGasPrice, Estimated: true, TooHigh: steep, PerKGas: std.NewCoin("ugnot", 3), Used: use(1_380_000, 1_000_000, 3)}
	if got := NewTxGas(steep, use(1_380_000, 1_000_000, 3)); got != want {
		t.Errorf("steep price: %+v, want %+v", got, want)
	}
}

// What the command and the note under it show.
func TestTxGasText(t *testing.T) {
	t.Parallel()

	g := NewTxGas(FallbackGasPrice, GasUse{})
	fee := func(c std.Coin) string { return GasFee{Fee: c}.FeeText() }
	for _, tc := range []struct{ name, got, want string }{
		{"flag", g.Secure.WantedFlag(), "10_000_000"},
		{"fee", g.Secure.FeeText(), "0.03 GNOT"},
		{"price", g.Price.String(), "1ugnot/1000gas"},
		{"per 1000 gas", g.PerKGas.String(), "3ugnot"},
		{"per 1000 gas, rounded up", NewTxGas(std.GasPrice{Gas: 700, Price: std.NewCoin("ugnot", 1)}, GasUse{}).PerKGas.String(), "5ugnot"}, // 4.29
		{"wanted", g.Secure.WantedText(), "10 M"},
		{"wanted, exact", GasFee{Wanted: 37_600_000}.WantedText(), "37.6 M"},
		{"wanted, the old gas", GasFee{Wanted: 1_000_000_000}.WantedText(), "1000 M"},
		{"max, rounded up", GasUse{Max: 18_812_345}.MaxText(), "18.9 M"},
		{"max, small", GasUse{Max: 4_000}.MaxText(), "0.1 M"},
		{"max, from a hostile indexer", GasUse{Max: math.MaxInt64}.MaxText(), "9223372036854.8 M"},
		{"median", GasUse{Median: 17_000_000}.MedianText(), "17 M"},
		{"zero", fee(std.NewCoin("ugnot", 0)), "0 GNOT"},
		{"one ugnot", fee(std.NewCoin("ugnot", 1)), "0.000001 GNOT"},
		{"one GNOT", fee(std.NewCoin("ugnot", 1_000_000)), "1 GNOT"},
		{"fraction", fee(std.NewCoin("ugnot", 1_234_567_890)), "1234.56789 GNOT"},
		{"other denom", fee(std.NewCoin("foo", 1_234_567)), "1234567foo"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}
