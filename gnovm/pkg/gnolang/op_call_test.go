package gnolang

import (
	"testing"

	"github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

// entercrossingMachine builds a machine whose frame stack holds `depth` call
// frames, each interleaved with a non-call frame so the walk also exercises
// skipping them. m.Realm and every LastRealm are the same non-nil realm, so
// the implicit-switch gate is satisfied rather than vacuously true. The
// DEEPEST call frame (m.Frames[0]) is the one flagged, forcing a full walk.
func entercrossingMachine(depth int, budget int64, withCross, didCrossing bool) (*Machine, *Frame) {
	rlm := &Realm{Path: "gno.land/r/test/realm_a"}
	m := &Machine{
		Package:  &PackageValue{PkgPath: "gno.land/r/test/realm_a"},
		Realm:    rlm,
		GasMeter: types.NewGasMeter(budget),
	}
	for range depth {
		m.Frames = append(m.Frames,
			Frame{Func: &FuncValue{}, LastRealm: rlm},
			Frame{},
		)
	}
	m.Frames[0].WithCross = withCross
	m.Frames[0].DidCrossing = didCrossing
	return m, m.PeekCallFrame(1)
}

// TestDoOpEnterCrossingGasTotal pins the linear schedule: the walk charges
// OpCPUSlopeEnterCrossing per call frame visited, counting one extra virtual
// step for the faux deployer frame. Non-call frames do not count.
func TestDoOpEnterCrossingGasTotal(t *testing.T) {
	const slope = int64(OpCPUSlopeEnterCrossing)
	for _, tc := range []struct {
		name        string
		depth       int
		withCross   bool
		didCrossing bool
		want        int64
	}{
		{"first call", 1, true, false, 1 * slope},
		{"depth 2", 2, true, false, 2 * slope},
		{"depth 12", 12, true, false, 12 * slope},
		{"deep crossing", 100, true, false, 100 * slope},
		{"prior crossing", 100, false, true, 100 * slope},
		// No marked ancestor: the walk runs off the bottom and pays one
		// extra step for discovering the faux deployer frame.
		{"faux frame", 100, false, false, 101 * slope},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, fr1 := entercrossingMachine(tc.depth, tc.want, tc.withCross, tc.didCrossing)
			require.NotPanics(t, m.doOpEnterCrossing)
			require.Equal(t, tc.want*GasFactorCPU, m.GasMeter.GasConsumed())
			require.Equal(t, tc.want, m.Cycles)
			require.True(t, fr1.DidCrossing)
		})
	}
}

// TestDoOpEnterCrossingOutOfGas checks that a budget one gas short of the
// walk's cost aborts at the accept exit without marking the frame.
func TestDoOpEnterCrossingOutOfGas(t *testing.T) {
	const depth = 100
	want := int64(depth) * OpCPUSlopeEnterCrossing
	m, fr1 := entercrossingMachine(depth, want*GasFactorCPU-1, true, false)

	require.PanicsWithValue(t, types.OutOfGasError{Descriptor: "CPUCycles"}, m.doOpEnterCrossing)
	// The meter records the charge that broke the budget; Cycles is only
	// advanced after ConsumeGas returns, so it stays at zero.
	require.Equal(t, want*GasFactorCPU, m.GasMeter.GasConsumed())
	require.Equal(t, int64(0), m.Cycles)
	require.False(t, fr1.DidCrossing)
}

// TestHarnessSeedsCur pins the testing-stdlib exemption on the caller frame:
// t.Run hands a crossing sub-test the top-level test's cur, so the
// stale-capture check must not fire for a call dispatched by package testing.
func TestHarnessSeedsCur(t *testing.T) {
	t.Run("testing caller", func(t *testing.T) {
		m := &Machine{}
		m.Frames = append(m.Frames,
			Frame{Func: &FuncValue{PkgPath: TestingBasePkgPath}},
			Frame{Func: &FuncValue{Crossing: true}},
		)
		require.True(t, m.harnessSeedsCur())
	})

	t.Run("realm caller", func(t *testing.T) {
		m := &Machine{}
		m.Frames = append(m.Frames,
			Frame{Func: &FuncValue{PkgPath: "gno.land/r/test/realm_a"}},
			Frame{Func: &FuncValue{Crossing: true}},
		)
		require.False(t, m.harnessSeedsCur())
	})

	t.Run("no caller frame", func(t *testing.T) {
		m := &Machine{}
		m.Frames = append(m.Frames, Frame{Func: &FuncValue{Crossing: true}})
		require.False(t, m.harnessSeedsCur())
	})
}

// TestFuncDisplayName pins the closure fallback: a function literal has no
// Name, and an empty name made the identity panic unactionable.
func TestFuncDisplayName(t *testing.T) {
	require.Equal(t, "gno.land/r/test/realm_a.Target",
		funcDisplayName(&FuncValue{PkgPath: "gno.land/r/test/realm_a", Name: "Target"}))
	require.Equal(t, "gno.land/r/test/realm_a.<func literal>",
		funcDisplayName(&FuncValue{PkgPath: "gno.land/r/test/realm_a"}))
}

// TestDoOpEnterCrossingRealmMismatchChargesNoGas covers the implicit-switch
// gate: reaching a call frame whose LastRealm differs from the current realm
// with no cross(fn)(...) ancestor panics, and -- because the charge lands only
// at the accept exits -- the rejected walk costs no gas. Without this the gate
// branch has no coverage anywhere in the tree.
func TestDoOpEnterCrossingRealmMismatchChargesNoGas(t *testing.T) {
	rlm := &Realm{Path: "gno.land/r/test/realm_a"}
	other := &Realm{Path: "gno.land/r/test/realm_b"}
	m := &Machine{
		Package:  &PackageValue{PkgPath: "gno.land/r/test/realm_a"},
		Realm:    rlm,
		GasMeter: types.NewGasMeter(1 << 30),
	}
	// Deepest frame crossed from a different realm; top frame is clean, so
	// the walk accepts step 1 and rejects at step 2.
	m.Frames = append(m.Frames,
		Frame{Func: &FuncValue{}, LastRealm: other},
		Frame{Func: &FuncValue{}, LastRealm: rlm},
	)
	fr1 := m.PeekCallFrame(1)

	require.PanicsWithValue(t,
		"crossing could not find corresponding cross(fn)(...) call",
		m.doOpEnterCrossing)
	require.Equal(t, int64(0), m.GasMeter.GasConsumed())
	require.Equal(t, int64(0), m.Cycles)
	require.False(t, fr1.DidCrossing)
}

// TestClosureCaptureCountMismatch pins the upgrade boundary when a persisted
// FuncValue carries an older, shorter capture vector ([y]) while the restarted
// *FuncLitExpr expects [y, x]. Both direct (doOpCall) and deferred
// (doOpReturnCallDefers) calls must fail loudly instead of right-aligning [y]
// into x's slot and leaving y uninitialized.
func TestClosureCaptureCountMismatch(t *testing.T) {
	const src = `package testpkg
var saved func(bool) int
func init() {
	y, x := 11, 22
	saved = func(useRange bool) int {
		if !useRange {
			return y
		}
		res := 0
		for range func() []int { res = x; return nil }() {}
		return res
	}
}
func callDirect(useRange bool) int { return saved(useRange) }
func callDeferred(useRange bool)   { defer saved(useRange) }
`
	setup := func(t *testing.T) (*Machine, *FuncValue) {
		t.Helper()
		m := NewMachine("testpkg", nil)
		t.Cleanup(m.Release)
		m.RunFiles(m.MustParseFile("testpkg.gno", src))

		fv := m.Eval(m.MustParseExpr("saved"))[0].V.(*FuncValue)
		fle := fv.GetSource(m.Store).(*FuncLitExpr)
		require.Len(t, fle.HeapCaptures, 2)
		require.Equal(t, Name("y"), fle.HeapCaptures[0].Name)
		require.Equal(t, Name("x"), fle.HeapCaptures[1].Name)
		require.Len(t, fv.Captures, 2)
		return m, fv
	}

	t.Run("fresh_closure_succeeds", func(t *testing.T) {
		m, _ := setup(t)
		require.Equal(t, int64(11), m.Eval(m.MustParseExpr("callDirect(false)"))[0].GetInt())
		require.Equal(t, int64(22), m.Eval(m.MustParseExpr("callDirect(true)"))[0].GetInt())
	})

	for _, expr := range []string{"callDirect(false)", "callDirect(true)", "callDeferred(false)", "callDeferred(true)"} {
		t.Run("old_vector_"+expr, func(t *testing.T) {
			m, fv := setup(t)
			fv.Captures = fv.Captures[:1]
			require.PanicsWithValue(t,
				"closure capture count mismatch: have 1, want 2",
				func() { m.Eval(m.MustParseExpr(expr)) },
			)
		})
	}
}

// TestClosureSameCountCaptureOrderUpgradeBoundary pins the equal-length
// persisted-closure migration boundary for plain range operands and switch
// tags. Pre-fix master persisted [y, x] while the fixed preprocessor builds
// [x, y]. Because both have length 2, the runtime length guard cannot catch an
// unmigrated vector: it passes both direct and deferred calls and swaps x/y
// even when the conditional branch is skipped, requiring pre-activation
// old/new HeapCaptures comparison or capture-vector migration.
func TestClosureSameCountCaptureOrderUpgradeBoundary(t *testing.T) {
	for _, tc := range []struct{ name, stmt string }{
		{"range", "for range func() []int { _ = x; return nil }() {}"},
		{"switch_tag", "switch func() int { _ = x; return 0 }() {}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `package testpkg
var saved func(bool) int
var last int
func init() {
	y, x := 11, 22
	saved = func(takeBranch bool) int {
		if takeBranch { ` + tc.stmt + ` }
		last = y*10 + x
		return last
	}
}
func callDirect(takeBranch bool) int { return saved(takeBranch) }
func callDeferred(takeBranch bool)   { last = -1; defer saved(takeBranch) }
`
			m := NewMachine("testpkg", nil)
			t.Cleanup(m.Release)
			m.RunFiles(m.MustParseFile("testpkg.gno", src))

			fv := m.Eval(m.MustParseExpr("saved"))[0].V.(*FuncValue)
			fle := fv.GetSource(m.Store).(*FuncLitExpr)
			require.Len(t, fle.HeapCaptures, 2)
			require.Equal(t, Name("x"), fle.HeapCaptures[0].Name)
			require.Equal(t, Name("y"), fle.HeapCaptures[1].Name)

			// Fresh closure computes y*10 + x = 132 on both branches (direct and deferred).
			for _, arg := range []string{"false", "true"} {
				require.Equal(t, int64(132), m.Eval(m.MustParseExpr("callDirect(" + arg + ")"))[0].GetInt())
				m.Eval(m.MustParseExpr("callDeferred(" + arg + ")"))
				require.Equal(t, int64(132), m.Eval(m.MustParseExpr("last"))[0].GetInt())
			}

			// Unmigrated pre-upgrade [y, x] vector passes both guards and swaps x/y (231)
			// on direct and deferred calls across both branches.
			fv.Captures[0], fv.Captures[1] = fv.Captures[1], fv.Captures[0]
			for _, arg := range []string{"false", "true"} {
				require.Equal(t, int64(231), m.Eval(m.MustParseExpr("callDirect(" + arg + ")"))[0].GetInt())
				m.Eval(m.MustParseExpr("callDeferred(" + arg + ")"))
				require.Equal(t, int64(231), m.Eval(m.MustParseExpr("last"))[0].GetInt())
			}

			// Permuting the persisted vector to [x, y] restores 132 on both branches
			// for direct and deferred calls.
			fv.Captures[0], fv.Captures[1] = fv.Captures[1], fv.Captures[0]
			for _, arg := range []string{"false", "true"} {
				require.Equal(t, int64(132), m.Eval(m.MustParseExpr("callDirect(" + arg + ")"))[0].GetInt())
				m.Eval(m.MustParseExpr("callDeferred(" + arg + ")"))
				require.Equal(t, int64(132), m.Eval(m.MustParseExpr("last"))[0].GetInt())
			}
		})
	}
}
