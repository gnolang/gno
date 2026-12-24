package gnolang

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os"
	"os/exec"
	rdebug "runtime/debug"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	"github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

func heapPointerChain(n int, tail TypedValue) TypedValue {
	for range n {
		h := &HeapItemValue{Value: tail}
		tail = TypedValue{T: &PointerType{Elt: &InterfaceType{}}, V: PointerValue{TV: &h.Value, Base: h}}
	}
	return tail
}

func TestShallowFillSmallStack(t *testing.T) {
	for _, mode := range []string{"head", "readonly"} {
		t.Run(mode, func(t *testing.T) {
			if os.Getenv("GNO_SHALLOW_STACK") == mode {
				if mode == "readonly" {
					tv := heapPointerChain(10000, TypedValue{T: IntType})
					rdebug.SetMaxStack(128 << 10)
					require.False(t, tv.IsReadonlyBy(nil, nil, PkgID{}, PkgID{}))
				} else {
					m := NewMachineWithOptions(MachineOptions{PkgPath: "main", Output: io.Discard})
					m.RunFiles(m.MustParseFile("main.gno", `package main
func main() {
 var head any = 7
 for i := 0; i < 1500; i++ { v := head; head = &v }
 _ = head
}`))
					rdebug.SetMaxStack(128 << 10)
					m.RunMain()
				}
				return
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestShallowFillSmallStack$/"+mode+"$")
			cmd.Env = append(os.Environ(), "GNO_SHALLOW_STACK="+mode)
			out, err := cmd.CombinedOutput()
			if err != nil {
				if len(out) > 2500 {
					out = out[:2500]
				}
				t.Fatalf("helper failed: %v\n%s", err, out)
			}
		})
	}
}

type shallowReadStore struct {
	Store
	reads   int
	objects map[ObjectID]Object
}

func (s *shallowReadStore) GetObject(id ObjectID) Object {
	s.reads++
	obj, ok := s.objects[id]
	if !ok {
		panic("head read descended into the chain")
	}
	return obj
}

func TestShallowFillHeadDoesNotDescend(t *testing.T) {
	tail := TypedValue{T: &PointerType{Elt: &InterfaceType{}}, V: PointerValue{Base: RefValue{ObjectID: ObjectID{NewTime: 99}}}}
	head := heapPointerChain(20, tail)
	s := &shallowReadStore{}
	require.NotPanics(t, func() { fillValueTV(s, &head) })
	require.Zero(t, s.reads)
}

func TestShallowFillReadonlyVerdicts(t *testing.T) {
	own := NewRealm("gno.land/r/test/own").ID
	foreign := NewRealm("gno.land/r/test/foreign").ID
	for _, tc := range []struct {
		name         string
		real         bool
		owner, inner PkgID
		want         bool
	}{
		{"unreal wrapper", false, foreign, own, false},
		{"foreign inner", false, own, foreign, true},
		{"foreign real wrapper", true, foreign, own, true},
		{"own real wrapper", true, own, own, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &HeapItemValue{ObjectInfo: ObjectInfo{ID: ObjectID{PkgID: tc.owner}}, Value: TypedValue{V: &StructValue{ObjectInfo: ObjectInfo{ID: ObjectID{PkgID: tc.inner}}}}}
			if tc.real {
				h.ID.NewTime = 1
			}
			tv := TypedValue{V: PointerValue{Base: h, TV: &h.Value}}
			require.Equal(t, tc.want, tv.IsReadonlyBy(nil, nil, own, PkgID{}))
		})
	}
}

func TestShallowFillReadonlyGas(t *testing.T) {
	for _, n := range []int{1, 2, 20} {
		tv := heapPointerChain(n, TypedValue{T: IntType})
		gm := types.NewGasMeter(1000000)
		require.False(t, tv.IsReadonlyBy(nil, gm, PkgID{}, PkgID{}))
		require.Equal(t, types.Gas((n-1)*OpCPUSlopeReadonlyStep), gm.GasConsumed())
	}
}

// persistedChain stores length heap items, each pointing to the next and the
// last holding 42, and returns an unlinked pointer to the first.
func persistedChain(length uint64) (*shallowReadStore, TypedValue) {
	pid := NewRealm("gno.land/r/test/chain").ID
	s := &shallowReadStore{objects: make(map[ObjectID]Object)}
	tail := TypedValue{T: IntType}
	tail.SetInt(42)
	for i := uint64(1); i <= length; i++ {
		id := ObjectID{PkgID: pid, NewTime: i}
		s.objects[id] = &HeapItemValue{ObjectInfo: ObjectInfo{ID: id}, Value: tail}
		tail = TypedValue{T: &PointerType{Elt: &InterfaceType{}}, V: PointerValue{Base: RefValue{ObjectID: id}}}
	}
	return s, tail
}

func TestShallowFillPersistedSteps(t *testing.T) {
	t.Run("one load per dereference", func(t *testing.T) {
		s, tail := persistedChain(20)
		fillValueTV(s, &tail)
		require.Equal(t, 1, s.reads, "loading head links only its own base")
		for want := 2; want <= 20; want++ {
			tail = tail.V.(PointerValue).Deref(s)
			require.Equal(t, want, s.reads)
		}
		tail = tail.V.(PointerValue).Deref(s)
		require.Equal(t, int64(42), tail.GetInt())
	})
	t.Run("printing stops at depth bound", func(t *testing.T) {
		s, tail := persistedChain(10000)
		var out bytes.Buffer
		require.NoError(t, tail.WriteStringTo(&out, s))
		require.Contains(t, out.String(), "...")
		require.NotContains(t, out.String(), "<nil>")
		require.LessOrEqual(t, s.reads, nestedLimit+1, "depth limit must precede transitive loading")
	})
}

func newShallowStore() *defaultStore {
	base := dbadapter.StoreConstructor(memdb.NewMemDB(), types.StoreOptions{})
	tree := dbadapter.StoreConstructor(memdb.NewMemDB(), types.StoreOptions{})
	return NewStore(NewAllocator(math.MaxInt64), base, tree)
}

func TestShallowFillAcrossTransactions(t *testing.T) {
	st := newShallowStore()
	const path = "gno.land/r/test/chain"
	tx := st.BeginTransaction(nil, nil, nil, nil)
	m := NewMachineWithOptions(MachineOptions{PkgPath: path, Store: tx, Output: io.Discard})
	m.RunMemPackage(&std.MemPackage{Type: MPUserProd, Name: "chain", Path: path, Files: []*std.MemFile{
		{Name: "gnomod.toml", Body: GenGnoModLatest(path)},
		{Name: "chain.gno", Body: `package chain
var head any
func init() {
 head = 42
 for i := 0; i < 30; i++ { v := head; head = &v }
}
func read() { _ = head }
func main() {
 _, ok := head.(*any)
 println(ok)
 p := head
 for i := 0; i < 5; i++ { p = *(p.(*any)) }
 _, ok = p.(*any)
 println(ok)
 for i := 5; i < 30; i++ { p = *(p.(*any)) }
 println(p)
}`},
	}}, true)
	tx.Write()
	m.Release()
	for range 2 {
		st.ClearObjectCache()
		tx = st.BeginTransaction(nil, nil, nil, nil)
		var out bytes.Buffer
		m = NewMachineWithOptions(MachineOptions{PkgPath: path, Store: tx, Output: &out})
		m.SetActivePackage(tx.GetPackage(path, false))
		spy := &shallowCountingStore{Store: tx}
		m.Store = spy
		m.Eval(Call(X("read")))
		require.LessOrEqual(t, spy.reads, 5, "head read must not load the persisted chain")
		m.RunMain()
		require.Equal(t, "true\ntrue\n42\n", out.String())
		tx.Write()
		m.Release()
	}
}

func TestShallowFillReadonlyColdWarm(t *testing.T) {
	own := NewRealm("gno.land/r/test/own").ID
	foreign := NewRealm("gno.land/r/test/foreign").ID
	for _, inner := range []PkgID{own, foreign} {
		id := ObjectID{PkgID: own, NewTime: 1}
		h := &HeapItemValue{ObjectInfo: ObjectInfo{ID: id}, Value: TypedValue{V: &StructValue{ObjectInfo: ObjectInfo{ID: ObjectID{PkgID: inner}}}}}
		s := &shallowReadStore{objects: map[ObjectID]Object{id: h}}
		tv := TypedValue{V: PointerValue{Base: RefValue{ObjectID: id}}}
		probe := heapPointerChain(1, tv)
		gm := types.NewGasMeter(1)
		require.Panics(t, func() { probe.IsReadonlyBy(s, gm, own, PkgID{}) })
		require.Zero(t, s.reads, "out of gas must precede loading the next pointer base")
		for range 2 {
			require.Equal(t, inner == foreign, tv.IsReadonlyBy(s, types.NewGasMeter(10000), own, PkgID{}))
		}
		require.Equal(t, 1, s.reads)
	}
}

func TestShallowFillAddressSelection(t *testing.T) {
	pid := NewRealm("gno.land/r/test/slots").ID
	id := ObjectID{PkgID: pid, NewTime: 1}
	target := TypedValue{T: &StructType{}, V: RefValue{ObjectID: ObjectID{PkgID: pid, NewTime: 2}}}
	for name, obj := range map[string]Object{
		"array":     &ArrayValue{List: []TypedValue{target}},
		"struct":    &StructValue{Fields: []TypedValue{target}},
		"block":     &Block{Values: []TypedValue{target}},
		"heap item": &HeapItemValue{Value: target},
	} {
		t.Run(name, func(t *testing.T) {
			s := &shallowReadStore{objects: map[ObjectID]Object{id: obj}}
			tv := TypedValue{T: &PointerType{Elt: target.T}, V: PointerValue{Base: RefValue{ObjectID: id}}}
			require.NotPanics(t, func() { fillValueTV(s, &tv) })
			require.Equal(t, 1, s.reads)
			pv := tv.V.(PointerValue)
			require.Equal(t, target.V, pv.TV.V)
			require.Panics(t, func() { pv.Deref(s) })
			require.Equal(t, 2, s.reads)
		})
	}
}

func TestShallowFillRefHash(t *testing.T) {
	if !debugAssert {
		t.Skip("hash validation requires debugAssert")
	}
	pid := NewRealm("gno.land/r/test/hash").ID
	id := ObjectID{PkgID: pid, NewTime: 1}
	ref := RefValue{ObjectID: id, Hash: ValueHash{HashBytes([]byte("claimed"))}}
	s := &shallowReadStore{objects: map[ObjectID]Object{id: &HeapItemValue{}}}
	for _, value := range []Value{ref, PointerValue{Base: ref}} {
		tv := TypedValue{V: value}
		require.PanicsWithValue(t, fmt.Sprintf("hash chain broken at %s: parent claims child hash %X, but child has %X", id, ref.Hash.Bytes(), ValueHash{}.Bytes()), func() { fillValueTV(s, &tv) })
	}
}

func TestShallowFillReadonlyAllocations(t *testing.T) {
	for _, n := range []int{2, 100000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			tv := heapPointerChain(n, TypedValue{T: IntType})
			allocs := testing.AllocsPerRun(3, func() {
				if tv.IsReadonlyBy(nil, nil, PkgID{}, PkgID{}) {
					panic("unexpected readonly chain")
				}
			})
			require.LessOrEqual(t, allocs, float64(1), "warm readonly walks need constant scratch space")
		})
	}
}

// Reading a slot whose pointer is already linked must not box a new
// PointerValue into the slot.
func TestShallowFillLinkedPointerAllocations(t *testing.T) {
	hiv := &HeapItemValue{Value: TypedValue{T: IntType}}
	hiv.Value.SetInt(7)
	sv := &StructValue{Fields: []TypedValue{{T: IntType}}}
	ptrT := &PointerType{Elt: IntType}
	cases := []struct {
		name string
		pv   PointerValue
	}{
		{"heap item base", PointerValue{TV: &hiv.Value, Base: hiv, Index: 0}},
		{"struct field base", PointerValue{TV: &sv.Fields[0], Base: sv, Index: 0}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			slot := TypedValue{T: ptrT, V: c.pv}
			fill := testing.AllocsPerRun(100, func() { fillValueTV(nil, &slot) })
			b := &Block{Values: []TypedValue{{T: ptrT, V: c.pv}}}
			read := testing.AllocsPerRun(100, func() { _ = b.GetPointerToInt(nil, 0) })
			require.Zero(t, fill, "fillValueTV")
			require.Zero(t, read, "Block.GetPointerToInt")
		})
	}
}

func TestShallowFillReadonlyCycles(t *testing.T) {
	own := NewRealm("gno.land/r/test/own").ID
	foreign := NewRealm("gno.land/r/test/foreign").ID
	for _, tc := range []struct {
		name     string
		prefix   int
		self     bool
		gasLimit types.Gas
	}{
		{"self cycle", 0, true, 10000},
		{"mutual cycle", 0, false, 10000000},
		{"long prefix to mutual cycle", 10000, false, 10000000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := &HeapItemValue{}, &HeapItemValue{}
			if tc.self {
				a = b
			}
			a.Value = TypedValue{V: PointerValue{Base: b, TV: &b.Value}}
			b.Value = TypedValue{V: PointerValue{Base: a, TV: &a.Value}}
			head := heapPointerChain(tc.prefix, b.Value)
			gm := types.NewGasMeter(tc.gasLimit)
			require.False(t, head.IsReadonlyBy(nil, gm, own, PkgID{}))
			require.Positive(t, gm.GasConsumed())
			b.ID = ObjectID{PkgID: foreign, NewTime: 1}
			require.True(t, head.IsReadonlyBy(nil, nil, own, PkgID{}))
			require.False(t, head.IsReadonlyBy(nil, nil, own, foreign), "own-package exemption also applies to real wrappers")
		})
	}
}

func TestShallowFillReadGasIndependent(t *testing.T) {
	var costs []types.Gas
	for _, n := range []int{2, 1000} {
		m := NewMachineWithOptions(MachineOptions{PkgPath: "main", Output: io.Discard})
		m.RunFiles(m.MustParseFile("main.gno", fmt.Sprintf(`package main
var head any
func init() {
 head = 7
 for i := 0; i < %d; i++ { v := head; head = &v }
}
func read() { for i := 0; i < 20; i++ { _ = head } }
`, n)))
		m.GasMeter = types.NewGasMeter(1000000)
		m.Eval(Call(X("read")))
		costs = append(costs, m.GasMeter.GasConsumed())
		m.Release()
	}
	// The old eager walk was unmetered, so it also passes this forward guard.
	require.Positive(t, costs[0])
	require.Equal(t, costs[0], costs[1])
}

func BenchmarkShallowReadonlyStep(b *testing.B) {
	// Matches maxAllocTx in gno.land/pkg/sdk/vm/keeper.go.
	const maxAlloc = 500_000_000
	// One heap item and pointer per entry, plus the construction slice's slots.
	maxItems := int((maxAlloc - allocArray - allocSlice) / (allocHeapItem + allocPointer + allocArrayItem))
	for _, isReal := range []bool{false, true} {
		for _, layout := range []string{"sequential", "strided", "random"} {
			for _, n := range []int{10000, 100000, 1000000, maxItems} {
				b.Run(fmt.Sprintf("real=%t/%s/%d", isReal, layout, n), func(b *testing.B) {
					items := make([]*HeapItemValue, n)
					pointers := make([]TypedValue, n)
					own := NewRealm("gno.land/r/test/own").ID
					pt := &PointerType{Elt: &InterfaceType{}}
					for i := range items {
						h := &HeapItemValue{Value: TypedValue{T: IntType}}
						if isReal {
							h.ID = ObjectID{PkgID: own, NewTime: 1}
						}
						items[i] = h
						pointers[i] = TypedValue{T: pt, V: PointerValue{TV: &h.Value, Base: h}}
					}
					order := make([]int, n)
					for i := range order {
						order[i] = i
						if layout == "strided" {
							order[i] = (i * 7919) % n
						}
					}
					if layout == "random" {
						rand.New(rand.NewSource(1)).Shuffle(n, func(i, j int) { order[i], order[j] = order[j], order[i] })
					}
					// Link only after allocation so both object streams follow the layout.
					for i := 0; i < n-1; i++ {
						items[order[i]].Value = pointers[order[i+1]]
					}
					tv := pointers[order[0]]
					gm := types.NewGasMeter(math.MaxInt64)
					if tv.IsReadonlyBy(nil, gm, own, PkgID{}) {
						b.Fatal("unexpected readonly chain")
					}
					// The gas total also checks that the permutation visits every item once.
					require.Equal(b, types.Gas(n-1)*OpCPUSlopeReadonlyStep, gm.GasConsumed())
					b.ReportAllocs()
					b.ResetTimer()
					for range b.N {
						if tv.IsReadonlyBy(nil, gm, own, PkgID{}) {
							b.Fatal("unexpected readonly chain")
						}
					}
					b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*n), "ns/step")
				})
			}
		}
	}
}

type shallowCountingStore struct {
	Store
	reads int
}

func (s *shallowCountingStore) GetObject(id ObjectID) Object {
	s.reads++
	return s.Store.GetObject(id)
}

func TestShallowFillPointerWriteGas(t *testing.T) {
	m := NewMachineWithOptions(MachineOptions{PkgPath: "gno.land/r/test/write", Output: io.Discard})
	defer m.Release()
	m.RunFiles(m.MustParseFile("write.gno", `package write
var x int
var p = &x
func write() { *p = 10 }
`))
	m.GasMeter = types.NewGasMeter(1000000)
	m.Eval(Call(X("write")))
	t.Logf("single pointer write: %d gas", m.GasMeter.GasConsumed())
	require.Equal(t, types.Gas(1281), m.GasMeter.GasConsumed()) // Forward guard pinned to the eager implementation.
}

func TestShallowFillPrintingAcrossTransactions(t *testing.T) {
	st := newShallowStore()
	const path = "gno.land/r/test/printing"
	tx := st.BeginTransaction(nil, nil, nil, nil)
	m := NewMachineWithOptions(MachineOptions{PkgPath: path, Store: tx, Output: io.Discard})
	m.RunMemPackage(&std.MemPackage{Type: MPUserProd, Name: "printing", Path: path, Files: []*std.MemFile{
		{Name: "gnomod.toml", Body: GenGnoModLatest(path)},
		{Name: "printing.gno", Body: `package printing
type T struct { X int }
var pp **int
var pt *T
var parr *[2]int
var pany *any
func init() {
 x := 10; p := &x; pp = &p
 pt = &T{20}
 parr = &[2]int{30, 40}
 var a any = 50; pany = &a
}
func warm() { _ = **pp; _ = pt.X; _ = parr[0]; _ = *pany }
func main() { println(pp); println(pt); println(parr); println(pany) }
`},
	}}, true)
	tx.Write()
	m.Release()
	for _, warm := range []bool{false, true} {
		st.ClearObjectCache()
		gm := types.NewGasMeter(10000000)
		tx = st.BeginTransaction(nil, nil, nil, gm)
		var out bytes.Buffer
		m = NewMachineWithOptions(MachineOptions{PkgPath: path, Store: tx, Output: &out})
		m.SetActivePackage(tx.GetPackage(path, false))
		if warm {
			m.Eval(Call(X("warm")))
		}
		m.RunMain()
		require.Equal(t, "&(&(10 int) *int)\n&(struct{(20 int)} gno.land/r/test/printing.T)\n&(array[(30 int),(40 int)] [2]int)\n&(50 int)\n", out.String())
		out.Reset()
		st.ClearObjectCache()
		tx.ClearObjectCache()
		m.SetActivePackage(tx.GetPackage(path, false))
		var printGas types.Gas
		for i, name := range []string{"pp", "pt", "parr", "pany"} {
			tv := m.Eval(X(name))[0]
			var wrapped bytes.Buffer
			before := gm.GasConsumed()
			require.NoError(t, tv.WriteStringTo(&wrapped, tx))
			printGas += gm.GasConsumed() - before
			want := []string{
				"(&(&(10 int) *int) **int)",
				"(&(struct{(20 int)} gno.land/r/test/printing.T) *gno.land/r/test/printing.T)",
				"(&(array[(30 int),(40 int)] [2]int) *[2]int)",
				"(&(50 int) *interface {})",
			}
			require.Equal(t, want[i], wrapped.String())
		}
		if !warm {
			require.Greater(t, printGas, types.Gas(0), "printing must charge store decoding")
		}
		m.RunMain()
		require.Equal(t, "&(&(10 int) *int)\n&(struct{(20 int)} gno.land/r/test/printing.T)\n&(array[(30 int),(40 int)] [2]int)\n&(50 int)\n", out.String())
		tx.Write()
		m.Release()
	}
}
