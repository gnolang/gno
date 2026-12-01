package gnolang

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gnolang/gno/gnovm/pkg/gasprof"
	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	"github.com/gnolang/gno/tm2/pkg/store/iavl"
	stypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

// net returns the reconcilable gas total (gross dimensions minus refunds).
func netGas(tot gasprof.Totals) int64 {
	return tot.CPU + tot.Alloc + tot.Store + tot.Other - tot.Refund
}

func newGasProfMachine(t *testing.T, pkgPath, src string) *Machine {
	t.Helper()
	db := memdb.NewMemDB()
	baseStore := dbadapter.StoreConstructor(db, stypes.StoreOptions{})
	iavlStore := iavl.StoreConstructor(db, stypes.StoreOptions{})
	gnoStore := NewStore(nil, baseStore, iavlStore)
	m := NewMachine(pkgPath, gnoStore)
	// The profiler observes a GasMeter, so wire one (an infinite meter never
	// affects execution). This is the CPU + alloc seam the dev surface uses.
	m.GasMeter = stypes.NewInfiniteGasMeter()
	m.RunMemPackage(&std.MemPackage{
		Type:  MPUserProd,
		Name:  pkgPath[strings.LastIndexByte(pkgPath, '/')+1:],
		Path:  pkgPath,
		Files: []*std.MemFile{{Name: "gas.gno", Body: src}},
	}, true)
	return m
}

// Attribution test: run a program with a KNOWN call structure (method,
// recursion, closure, plain func) and assert the profiler produces the right
// qualified frame names, captures both CPU and alloc gas, and reconciles
// exactly with the gas meter. Keep the workload small (fib(8)) so it's fast.
const gasProfAttrSrc = `package attr

type Tree struct{ n int }

func (t *Tree) Insert(v int) { t.n += triangular(v) }

func triangular(v int) int {
	s := 0
	for i := 0; i < v; i++ {
		s += i
	}
	return s
}

func fib(n int) int {
	if n < 2 {
		return n
	}
	return fib(n-1) + fib(n-2)
}

func Run() []int {
	t := &Tree{}
	t.Insert(30)
	square := func(x int) int { return x * x }
	out := make([]int, 0, 8) // force some allocation gas
	out = append(out, t.n, fib(8), square(9))
	return out
}
`

func TestGasProf_attributionAndConservation(t *testing.T) {
	const pkgPath = "gno.land/r/demo/attr"
	m := newGasProfMachine(t, pkgPath, gasProfAttrSrc)
	defer m.Release()

	gc0 := m.GasMeter.GasConsumed()
	prof := m.enableGasProfiler()
	require.NotNil(t, prof, "machine must have a meter to profile")
	res := m.Eval(Call(X("Run")))
	m.disableGasProfiler()
	gc1 := m.GasMeter.GasConsumed()

	require.Len(t, res, 1)

	nodes := prof.Nodes()

	// Qualified frame identities the machine must produce.
	require.NotNil(t, prof.Node("gno.land/r/demo/attr.Run"))
	require.NotNil(t, prof.Node("gno.land/r/demo/attr.triangular"))
	require.NotNil(t, prof.Node("gno.land/r/demo/attr.fib"))
	require.NotNil(t, prof.Node("(*gno.land/r/demo/attr.Tree).Insert")) // pointer method
	require.NotNil(t, prof.Node("gno.land/r/demo/attr.(anonymous)"))    // closure
	// Full call chain Run -> Insert -> triangular attributed correctly.
	requireEdge(t, nodes, "gno.land/r/demo/attr.Run", "(*gno.land/r/demo/attr.Tree).Insert")
	requireEdge(t, nodes, "(*gno.land/r/demo/attr.Tree).Insert", "gno.land/r/demo/attr.triangular")
	// Recursion nests a fib frame directly under another fib frame.
	requireEdge(t, nodes, "gno.land/r/demo/attr.fib", "gno.land/r/demo/attr.fib")

	// cpu and alloc are captured here; the test surface charges no store gas.
	tot := prof.Totals()
	require.Positive(t, tot.CPU, "cpu gas captured")
	require.Positive(t, tot.Alloc, "alloc gas captured")
	require.Zero(t, tot.Store, "store gas is not charged on the test surface")

	// Reconciliation invariant: the profile's dimensions sum exactly to the gas
	// the meter recorded for this call. Nothing dropped, nothing double-counted.
	require.Equal(t, gc1-gc0, netGas(tot), "profile must reconcile with the meter")
}

// Defer + recovered panic drives the O(1) Pop path through unwinding: the
// deferred closure and the function it calls must be attributed to the defer
// frame (not stranded), and the cursor must survive the recovery so the
// profile still reconciles. Reconciliation alone is cursor-blind, so we also
// assert the attribution chains.
const gasProfDeferSrc = `package deferp

func leaf() int {
	s := 0
	for i := 0; i < 60; i++ {
		s += i
	}
	panic("boom")
}

func cleanup() int {
	s := 0
	for i := 0; i < 40; i++ {
		s += i
	}
	return s
}

func guarded() (out int) {
	defer func() {
		if r := recover(); r != nil {
			out = cleanup()
		}
	}()
	return leaf()
}

func Run() int { return guarded() }
`

func TestGasProf_deferAndRecoveredPanic(t *testing.T) {
	m := newGasProfMachine(t, "gno.land/r/demo/deferp", gasProfDeferSrc)
	defer m.Release()

	gc0 := m.GasMeter.GasConsumed()
	prof := m.enableGasProfiler()
	require.NotNil(t, prof)
	res := m.Eval(Call(X("Run")))
	m.disableGasProfiler()
	gc1 := m.GasMeter.GasConsumed()
	require.Len(t, res, 1)

	nodes := prof.Nodes()

	// leaf's pre-panic charge landed on leaf, under guarded.
	requireEdge(t, nodes, "gno.land/r/demo/deferp.guarded", "gno.land/r/demo/deferp.leaf")
	// The deferred closure ran and charged gas under guarded (not stranded on leaf).
	requireEdge(t, nodes, "gno.land/r/demo/deferp.guarded", "gno.land/r/demo/deferp.(anonymous)")
	// cleanup, called from the deferred closure, is attributed to it.
	requireEdge(t, nodes, "gno.land/r/demo/deferp.(anonymous)", "gno.land/r/demo/deferp.cleanup")
	// Cursor survived the unwind: the profile still reconciles.
	require.Equal(t, gc1-gc0, netGas(prof.Totals()))
}

// A finite meter that runs out mid-execution must still reconcile — the final
// aborting charge is recorded before the meter panics.
func TestGasProf_outOfGasReconciles(t *testing.T) {
	const pkgPath = "gno.land/r/demo/attr"

	// Measure the full cost with an infinite meter.
	m1 := newGasProfMachine(t, pkgPath, gasProfAttrSrc)
	p1 := m1.enableGasProfiler()
	require.NotNil(t, p1)
	m1.Eval(Call(X("Run")))
	total := m1.GasMeter.GasConsumed()
	m1.Release()
	require.Positive(t, total)

	// Re-run with a finite meter set to run out partway through.
	m := newGasProfMachine(t, pkgPath, gasProfAttrSrc)
	defer m.Release()
	m.GasMeter = stypes.NewGasMeter(total / 2)
	gc0 := m.GasMeter.GasConsumed()
	prof := m.enableGasProfiler()
	require.NotNil(t, prof)
	func() {
		defer func() { _ = recover() }() // swallow OutOfGasError
		m.Eval(Call(X("Run")))
	}()
	// Disable didn't run (panic), so read through the still-wrapped meter.
	gc1 := m.GasMeter.GasConsumed()

	require.True(t, m.GasMeter.IsOutOfGas(),
		"the finite meter must actually run out, else this degrades into the plain reconciliation test")
	require.Greater(t, gc1, gc0, "meter consumed gas")
	require.LessOrEqual(t, gc1, total, "did not exceed the full cost")
	require.Equal(t, gc1-gc0, netGas(prof.Totals()),
		"out-of-gas profile must include the final charge and reconcile")
}

// Alloc gas must land on the allocating function, and CPU gas on the crunching
// one — reconciliation can't catch mis-attribution between dimensions/functions.
const gasProfAllocSrc = `package allocp

func allocator() int {
	a := make([]int, 500)
	return len(a)
}

func cruncher() int {
	s := 0
	for i := 0; i < 500; i++ {
		s += i
	}
	return s
}

func Run() int { return allocator() + cruncher() }
`

func TestGasProf_dimensionAttribution(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not on PATH")
	}
	m := newGasProfMachine(t, "gno.land/r/demo/allocp", gasProfAllocSrc)
	defer m.Release()
	prof := m.enableGasProfiler()
	require.NotNil(t, prof)
	m.Eval(Call(X("Run")))
	m.disableGasProfiler()
	require.Positive(t, prof.Totals().Alloc)

	dir := t.TempDir()
	path := filepath.Join(dir, "gas.pprof")
	f, err := os.Create(path)
	require.NoError(t, err)
	require.NoError(t, prof.WritePprof(f))
	require.NoError(t, f.Close())

	// flatCum parses `go tool pprof -top` and returns the flat and cumulative
	// gas of the first function whose name contains fn, for the given dimension.
	// A -top data line is: "<flat> <flat%> <sum%> <cum> <cum%> <name>"; the flat
	// and cum columns carry a "gas" unit suffix except for a zero value, which
	// pprof renders as a bare "0" — so parse by column, tolerating either form.
	parseGas := func(tok string) int64 {
		n, err := strconv.ParseInt(strings.TrimSuffix(tok, "gas"), 10, 64)
		require.NoError(t, err, "unparseable pprof value %q", tok)
		return n
	}
	// lookup reports ok=false when fn is absent: pprof -top hides a function
	// whose value in the selected dimension is zero.
	lookup := func(index, fn string) (flat, cum int64, ok bool, out []byte) {
		out, err := exec.Command(goBin, "tool", "pprof", "-top",
			"-sample_index="+index, "-nodecount=40", path).CombinedOutput()
		require.NoError(t, err, "%s", out)
		for line := range strings.SplitSeq(string(out), "\n") {
			if !strings.Contains(line, fn) {
				continue
			}
			f := strings.Fields(line)
			require.GreaterOrEqual(t, len(f), 6, "unexpected pprof -top line: %q", line)
			return parseGas(f[0]), parseGas(f[3]), true, out
		}
		return 0, 0, false, out
	}
	flatCum := func(index, fn string) (flat, cum int64) {
		flat, cum, ok, out := lookup(index, fn)
		if !ok {
			t.Fatalf("function %q not found in %s -top:\n%s", fn, index, out)
		}
		return flat, cum
	}

	// Assert magnitudes, not mere presence: both functions appear in both
	// dimensions, so a Contains check would pass even with attribution swapped.
	// CPU concentrates in the crunching loop; allocation concentrates in the
	// allocator's call subtree (the make lands on a .uverse.make child, so
	// compare allocator's CUMULATIVE alloc, not its flat).
	crunchCPU, _ := flatCum("cpu_gas", "allocp.cruncher")
	allocCPU, _ := flatCum("cpu_gas", "allocp.allocator")
	require.Greater(t, crunchCPU, allocCPU, "cruncher must dominate the cpu dimension")

	_, allocAllocCum := flatCum("alloc_gas", "allocp.allocator")
	// cruncher allocates nothing, so pprof may leave it out of the alloc view
	// entirely; when it does, confirm from the profiler's own tree that its
	// alloc gas really is zero rather than lost.
	_, crunchAllocCum, ok, _ := lookup("alloc_gas", "allocp.cruncher")
	if !ok {
		crunch := prof.Node("gno.land/r/demo/allocp.cruncher")
		require.NotNil(t, crunch, "cruncher present in the profile tree")
		require.Zero(t, crunch.Alloc, "cruncher absent from alloc_gas -top only because it charged no alloc gas")
	}
	require.Greater(t, allocAllocCum, crunchAllocCum, "allocator's subtree must dominate the alloc dimension")
}

// disableGasProfiler must restore both the machine meter and the allocator's
// original meter, leaving accounting identical to a never-profiled machine.
func TestGasProf_disableRestoresMeters(t *testing.T) {
	m := newGasProfMachine(t, "gno.land/r/demo/attr", gasProfAttrSrc)
	defer m.Release()

	origGasMeter := m.GasMeter
	origAllocMeter := m.Alloc.GetGasMeter() // nil on the test surface

	m.enableGasProfiler()
	require.NotSame(t, origGasMeter, m.GasMeter, "meter is wrapped while profiling")
	m.Eval(Call(X("Run")))
	m.disableGasProfiler()

	require.Same(t, origGasMeter, m.GasMeter, "machine meter restored exactly")
	require.Equal(t, origAllocMeter, m.Alloc.GetGasMeter(), "alloc meter restored exactly")
	_, stillWrapped := m.GasMeter.(interface{ Unwrap() stypes.GasMeter })
	require.False(t, stillWrapped, "wrapper removed")
}

// requireEdge asserts the call tree holds a direct parent -> child edge.
// Stricter than substring-matching a rendered tree: it pins the actual
// parent/child relationship rather than two names appearing near each other.
func requireEdge(t *testing.T, nodes []gasprof.NodeStats, parent, child string) {
	t.Helper()
	for _, n := range nodes {
		if n.Func == child && n.Parent == parent {
			// The folded-string assertions this replaced only rendered nodes
			// with non-zero gas, so keep that requirement: without it, booking
			// every charge to the root still leaves the tree shape intact and
			// the edge assertions green.
			require.Positive(t, n.Gross(), "edge %q -> %q carries no gas", parent, child)
			return
		}
	}
	t.Fatalf("no call-tree edge %q -> %q", parent, child)
}

// Attaching a profiler to an already-profiled machine must not wrap the meter a
// second time: a double wrap records every charge twice, so the profile would
// no longer reconcile with the meter. Sharing one profiler across machines is
// unaffected — that is one attach per machine.
func TestGasProf_attachIsIdempotent(t *testing.T) {
	const pkgPath = "gno.land/r/demo/attr"
	m := newGasProfMachine(t, pkgPath, gasProfAttrSrc)
	defer m.Release()

	prof := m.enableGasProfiler()
	require.NotNil(t, prof)
	gc0 := m.GasMeter.GasConsumed()

	m.AttachGasProfiler(prof) // second attach: must be a no-op
	m.AttachGasProfiler(gasprof.New())

	res := m.Eval(Call(X("Run")))
	require.Len(t, res, 1)
	m.disableGasProfiler()

	require.Equal(t, m.GasMeter.GasConsumed()-gc0, netGas(prof.Totals()),
		"gas recorded once, not once per attach")
}

// A method expression (T.M(x)) passes the receiver as the first argument, so
// the frame has no Receiver; its name must still carry the receiver type and
// package, and match the name the same method gets when called on a value.
func TestGasProf_methodExpressionName(t *testing.T) {
	const pkgPath = "gno.land/r/demo/mexpr"
	m := newGasProfMachine(t, pkgPath, `package mexpr

type Tree struct{ n int }

func (t *Tree) Insert(v int) { t.n += v }

type Count int

func (c Count) Double() int { return int(c) * 2 }

func Run() int {
	t := &Tree{}
	(*Tree).Insert(t, 3)
	return Count.Double(Count(t.n))
}
`)
	defer m.Release()

	prof := m.enableGasProfiler()
	require.NotNil(t, prof)
	m.Eval(Call(X("Run")))
	m.disableGasProfiler()

	nodes := prof.Nodes()
	requireEdge(t, nodes, "gno.land/r/demo/mexpr.Run", "(*gno.land/r/demo/mexpr.Tree).Insert")
	requireEdge(t, nodes, "gno.land/r/demo/mexpr.Run", "gno.land/r/demo/mexpr.Count.Double")
}

// gasprof cannot import gnolang (gnolang imports gasprof), so it lists
// gnolang's gas descriptors as string literals. Pin that they still match.
func TestGasProf_gnolangDescriptorsClassified(t *testing.T) {
	for desc, wantStore := range map[string]bool{
		GasAminoEncodeDesc:   true,
		GasAminoDecodeDesc:   true,
		GasComputeMapKeyDesc: false, // cpu
	} {
		p := gasprof.New()
		gasprof.WrapMeter(stypes.NewInfiniteGasMeter(), p).ConsumeGas(10, desc)
		tot := p.Totals()
		if wantStore {
			require.Equal(t, int64(10), tot.Store, desc)
		} else {
			require.Equal(t, int64(10), tot.CPU, desc)
		}
	}
}

// A machine aborted by an unrecovered panic keeps its frames; Release must put
// the shared profiler's cursor back at the root for the next machine.
func TestGasProf_releaseResetsCursor(t *testing.T) {
	const pkgPath = "gno.land/r/demo/relp"
	m := newGasProfMachine(t, pkgPath, `package relp

func deep(n int) {
	if n == 0 {
		panic("boom")
	}
	deep(n - 1)
}
`)
	prof := gasprof.New()
	m.AttachGasProfiler(prof)
	require.Panics(t, func() { m.Eval(Call(X("deep"), X("3"))) })
	m.Release()

	before := prof.Node("(root)").Other
	gasprof.WrapMeter(stypes.NewInfiniteGasMeter(), prof).ConsumeGas(77, "txSize")
	require.Equal(t, before+77, prof.Node("(root)").Other, "cursor is back at the root")
}
