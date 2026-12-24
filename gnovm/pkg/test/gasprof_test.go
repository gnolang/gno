package test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/gnolang/gno/gnovm/pkg/gasprof"
	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/store"
	"github.com/stretchr/testify/require"
)

// gasProfileStoreMeters routes store I/O and amino gas into the
// profiler's store dimension when profiling, and returns (nil, nil) otherwise
// so normal gno test charges no store gas.
func TestGasProfileStoreMeters(t *testing.T) {
	// Off: no store metering.
	off := &TestOptions{}
	gctx, amino := off.gasProfileStoreMeters()
	require.Nil(t, gctx)
	require.Nil(t, amino)

	// On: store I/O (via the GasContext) and amino gas both land on the store
	// dimension, attributed to the current cursor.
	p := gasprof.New()
	on := &TestOptions{GasProfiler: p}
	gctx, amino = on.gasProfileStoreMeters()
	require.NotNil(t, gctx)
	require.NotNil(t, amino)

	p.Enter(gasprof.Frame{Func: "pkg.F"})
	gctx.ConsumeGas(59_000, "DepthReadFlat")      // store read
	gctx.ConsumeGas(24_000, "DepthSet")           // store write
	amino.ConsumeGas(1_200, "AminoEncodePerByte") // amino encode

	tot := p.Totals()
	require.Equal(t, int64(59_000+24_000+1_200), tot.Store, "store + amino gas in the store dimension")
	require.Zero(t, tot.CPU)
	require.Zero(t, tot.Alloc)
}

// End-to-end: a real profiled test run must actually drive store gas through
// the wired GasContext (the unit test above only exercises the helper in
// isolation). Store gas on the dev surface is dominated by package load.
func TestGasProfile_realRunChargesStoreGas(t *testing.T) {
	p, out, err := testProfiledPackage(t, "gno.land/r/demo/counter", map[string]string{
		"counter.gno":      "package counter\n\nvar count int\n\nfunc Inc() { count++ }\nfunc Get() int { return count }\n",
		"counter_test.gno": "package counter\n\nimport \"testing\"\n\nfunc TestInc(t *testing.T) {\n\tInc()\n\tif Get() != 1 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n",
	})
	require.NoError(t, err, out)

	// The store dimension is now non-zero (package load + realm persistence),
	// proving store gas flows through gasProfileStoreMeters end to end. cpu is
	// also captured; without the profiler the store dimension would be zero.
	require.Positive(t, p.Totals().Store, "profiled run must charge store gas")
	require.Positive(t, p.Totals().CPU)
}

// Filetest surface: profiling a filetest now captures store gas too. Before the
// fix, filetests wrapped the machine meter after the store already held the raw
// meter, so store I/O (nil GasContext) and amino gas bypassed the profiler.
func TestGasProfile_filetestChargesStoreGas(t *testing.T) {
	rootDir, err := filepath.Abs("../../../")
	require.NoError(t, err)

	opts := NewTestOptions(rootDir, os.Stderr, os.Stderr, nil)
	p := gasprof.New()
	opts.GasProfiler = p

	// A realm filetest that mutates persistent state: finalizing the realm
	// forces store WRITES, whose gas is deterministic and independent of cache
	// warmth. (A bare `package main` filetest only charges store READS for
	// stdlib/type loading, which a warm object cache can drive to zero — see
	// the storage gas cold/warm trap.) This keeps the gap-fix assertion robust
	// whether the test runs first or after a warmed package cache.
	source := `// PKGPATH: gno.land/r/demo/gasproftest
package gasproftest

var saved [][]int

func main() {
	row := make([]int, 0, 8)
	for i := 0; i < 8; i++ {
		row = append(row, i*i)
	}
	saved = append(saved, row)
	println(len(saved), len(row))
}

// Output:
// 1 8
`
	report, _, _, err := opts.RunFiletest("store_filetest.gno", []byte(source), opts.TestStore)
	require.NoError(t, err, report)

	tot := p.Totals()
	require.Positive(t, tot.CPU, "cpu gas captured")
	require.Positive(t, tot.Store, "filetest store gas now captured (the gap fix)")
}

// A realm filetest runs init and saves its package on a nested store
// transaction, which must charge store gas like the one main runs on: saving
// the same rows costs about the same from either place.
func TestGasProfile_filetestInitChargesStoreGas(t *testing.T) {
	rootDir, err := filepath.Abs("../../../")
	require.NoError(t, err)

	const fill = `
	for i := 0; i < 50; i++ {
		rows = append(rows, make([]int, 64))
	}
`
	storeGas := func(name, initBody, mainBody string) int64 {
		opts := NewTestOptions(rootDir, os.Stderr, os.Stderr, nil)
		opts.GasProfiler = gasprof.New()
		source := "// PKGPATH: gno.land/r/demo/" + name + "\npackage " + name + `

var rows [][]int

func init() {` + initBody + `}

func main() {` + mainBody + `}
`
		report, _, _, err := opts.RunFiletest(name+"_filetest.gno", []byte(source), opts.TestStore)
		require.NoError(t, err, report)
		return opts.GasProfiler.Totals().Store
	}

	inInit := storeGas("rowsinit", fill, "")
	inMain := storeGas("rowsmain", "", fill)
	t.Logf("store gas: init %d, main %d", inInit, inMain)
	require.InEpsilon(t, inMain, inInit, 0.05, "init and main must charge about the same store gas")
}

// The next package's load gas is charged to the same profiler, so the cursor
// must be back at the root once a failing test run returns. The panic crosses a
// realm boundary, so it escapes the machine with its call frames still on the
// cursor. (The testing harness recovers a plain gno panic, which unwinds the
// cursor by itself.)
func TestGasProfile_panickingTestResetsCursor(t *testing.T) {
	p, _, err := testProfiledPackage(t, "gno.land/r/demo/boom", map[string]string{
		"boom.gno":      "package boom\n\nfunc Deep(cur realm, n int) {\n\tif n == 0 {\n\t\tpanic(\"boom\")\n\t}\n\tDeep(cur, n-1)\n}\n",
		"boom_test.gno": "package boom\n\nimport \"testing\"\n\nfunc TestBoom(cur realm, t *testing.T) {\n\tDeep(cross(cur), 3)\n}\n",
	})
	require.Error(t, err, "the test panics")

	// Whatever the profiler records next must land at the root.
	before := p.Node("(root)").Other
	gasprof.WrapMeter(store.NewInfiniteGasMeter(), p).ConsumeGas(12345, "txSize")
	require.Equal(t, before+12345, p.Node("(root)").Other, "cursor was not reset to the root")
}

// A panic crossing a realm boundary inside revive() unwinds several call
// frames at once (PopUntilLastReviveFrame), so the profiler's cursor resyncs
// by depth. Gas charged after the revive must be booked under the caller
// again, not under the frames the panic left behind.
func TestGasProfile_reviveResyncsCursor(t *testing.T) {
	rootDir, err := filepath.Abs("../../../")
	require.NoError(t, err)

	opts := NewTestOptions(rootDir, os.Stderr, os.Stderr, nil)
	p := gasprof.New()
	opts.GasProfiler = p

	source := `// PKGPATH: gno.land/r/demo/reviveprof
package reviveprof

func deep(n int) {
	if n == 0 {
		panic("boom")
	}
	deep(n - 1)
}

func crossDeep(cur realm, n int) { deep(n) }

func after() int {
	s := 0
	for i := 0; i < 20; i++ {
		s += i
	}
	return s
}

func main(cur realm) {
	r := revive(func() { crossDeep(cross(cur), 3) })
	println(r, after())
}

// Output:
// boom 190
`
	report, _, _, err := opts.RunFiletest("revive_filetest.gno", []byte(source), opts.TestStore)
	require.NoError(t, err, report)

	main := p.Node("gno.land/r/demo/reviveprof.main")
	require.NotNil(t, main)
	after := p.Node("gno.land/r/demo/reviveprof.after")
	require.NotNil(t, after)
	require.Equal(t, main.Depth+1, after.Depth, "after() is a child of main, not of the revived frames")
	require.Equal(t, main.Func, after.Parent)
}

// testProfiledPackage writes files (plus a gnomod.toml) for pkgPath to a temp
// dir and runs Test on it with a fresh profiler, returning the profiler, the
// test output and Test's error.
func testProfiledPackage(t *testing.T, pkgPath string, files map[string]string) (*gasprof.Profiler, string, error) {
	t.Helper()
	rootDir, err := filepath.Abs("../../../")
	require.NoError(t, err)

	dir := t.TempDir()
	files["gnomod.toml"] = "module = \"" + pkgPath + "\"\ngno = \"0.9\"\n"
	for name, body := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644))
	}
	mpkg := gno.MustReadMemPackage(dir, pkgPath, gno.MPUserAll)

	var out bytes.Buffer
	opts := NewTestOptions(rootDir, &out, &out, nil)
	p := gasprof.New()
	opts.GasProfiler = p
	err = Test(mpkg, dir, opts)
	return p, out.String(), err
}
