package gnolang

import (
	"io"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
)

// smWarmCold deploys pkgs, then calls each case on the warm store and on a
// fresh store over the same database (a restart); both must agree.
func smWarmCold(t *testing.T, pkgs []icbPkg, cases []struct{ path, fn, want string }) {
	t.Helper()
	db := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	warm := NewStore(nil, db, db)
	for _, p := range pkgs {
		if e := cwDeploy(warm, p); e != "" {
			t.Fatalf("deploy %s: %s", p.path, firstLine(e))
		}
	}
	for _, c := range cases {
		w := cwCall(warm, c.path, c.fn)
		cold := NewStore(nil, db, db)
		m := NewMachineWithOptions(MachineOptions{Store: cold, Output: io.Discard})
		m.PreprocessAllFilesAndSaveBlockNodes()
		m.Release()
		k := cwCall(cold, c.path, c.fn)
		if !strings.Contains(w, c.want) || !strings.Contains(k, c.want) {
			t.Errorf("%s: warm %q, cold %q, want %q", c.fn, w, k, c.want)
		}
	}
}

const smSortLib = `
type Interface interface {
	Len() int
	Less(i, j int) bool
	Swap(i, j int)
}
type IntSlice []int
func (x IntSlice) Len() int { return len(x) }
func (x IntSlice) Less(i, j int) bool { return x[i] < x[j] }
func (x mut IntSlice) Swap(i, j int) { x[i], x[j] = x[j], x[i] }
func IsSorted(data Interface) bool {
	for i := data.Len() - 1; i > 0; i-- {
		if data.Less(i, i-1) {
			return false
		}
	}
	return true
}
func Sort(data mut Interface) { if data.Len() > 1 && data.Less(1, 0) { data.Swap(0, 1) } }
func SwapPlain(data Interface) { data.Swap(0, 1) }
func SwapValue(data Interface) { f := data.Swap; f(0, 1) }
type Holder struct{ I Interface }
func SwapHeld(h Holder) { h.I.Swap(0, 1) }
type Emb struct{ Interface }
func SwapEmb(e Emb) { e.Swap(0, 1) }
func SwapEmbValue(e Emb) { f := e.Swap; f(0, 1) }
`

// Decision (a): a plain interface may hold a value whose type has mut-receiver
// methods; a call through it runs read-only, so a write is refused at run time.
func TestV3StdlibPlainIfaceMutRecv(t *testing.T) {
	lib := icbPkg{"gno.land/p/demo/smsort", "0.10", smSortLib}
	vic := icbPkg{"gno.land/r/demo/smvic", "0.10", `
import "gno.land/p/demo/smsort"
var data = []int{2, 1}
func IsSorted(cur realm) bool { return smsort.IsSorted(smsort.IntSlice(data)) }
func IsSortedRO() bool { return smsort.IsSorted(smsort.IntSlice(data)) }
func Sort(cur realm) int { smsort.Sort(smsort.IntSlice(data)); return data[0] }
func SwapPlain(cur realm) int { smsort.SwapPlain(smsort.IntSlice(data)); return data[0] }
func SwapFresh(cur realm) int { x := []int{2, 1}; smsort.SwapPlain(smsort.IntSlice(x)); return x[0] }
func SwapValue(cur realm) int { smsort.SwapValue(smsort.IntSlice(data)); return data[0] }
func SwapHeld(cur realm) int { smsort.SwapHeld(smsort.Holder{I: smsort.IntSlice(data)}); return data[0] }
func SwapEmb(cur realm) int { smsort.SwapEmb(smsort.Emb{smsort.IntSlice(data)}); return data[0] }
func SwapEmbValue(cur realm) int { smsort.SwapEmbValue(smsort.Emb{smsort.IntSlice(data)}); return data[0] }
func SwapLocal(cur realm) int { var i smsort.Interface = smsort.IntSlice(data); i.Swap(0, 1); return data[0] }
var kept func(i, j int)
func Keep(cur realm) int { var i smsort.Interface = smsort.IntSlice(data); kept = i.Swap; return 0 }
func CallKept(cur realm) int { kept(0, 1); return data[0] }
func DeferKept(cur realm) int { defer kept(0, 1); return data[0] }
func Read(cur realm) int { return data[0] }
`}
	const roWrite = "PANIC: cannot modify object owned by another realm"
	const roStored = "PANIC: cannot directly modify readonly tainted object"
	smWarmCold(t, []icbPkg{lib, vic}, []struct{ path, fn, want string }{
		{vic.path, "IsSorted", "(false bool)"},
		{vic.path, "SwapPlain", roWrite},
		{vic.path, "SwapFresh", roWrite},
		{vic.path, "SwapValue", roWrite},
		{vic.path, "SwapHeld", roWrite},
		{vic.path, "SwapEmb", roWrite},
		{vic.path, "SwapEmbValue", roWrite},
		{vic.path, "SwapLocal", roWrite},
		{vic.path, "Keep", "(0 int)"}, // a method value of a plain interface is storable
		{vic.path, "CallKept", roStored},
		{vic.path, "DeferKept", roStored},
		{vic.path, "Read", "(2 int)"},
		{vic.path, "Sort", "(1 int)"}, // through mut I the write goes through
	})
}

const smBinLib = `
type ByteOrder interface {
	PutUint16(b mut []byte, v uint16)
	Uint16(b []byte) uint16
}
type littleEndian struct{}
func (littleEndian) PutUint16(b mut []byte, v uint16) { b[0] = byte(v); b[1] = byte(v >> 8) }
func (littleEndian) Uint16(b []byte) uint16 { return uint16(b[0]) | uint16(b[1])<<8 }
var LittleEndian littleEndian
type FuncOrder struct{ put func(b []byte, v uint16) }
func NewFuncOrder(f func(b []byte, v uint16)) FuncOrder { return FuncOrder{put: f} }
func (o FuncOrder) PutUint16(b mut []byte, v uint16) { o.put(b, v) }
func (o FuncOrder) Uint16(b []byte) uint16 { return 0 }
`

// Decision (b): a plain interface method may take mut data; the caller hands
// its own writable data to code that no realm can supply (Law B1).
func TestV3StdlibPlainIfaceMutParam(t *testing.T) {
	lib := icbPkg{"gno.land/p/demo/smbin", "0.10", smBinLib}
	imp := "import \"gno.land/p/demo/smbin\"\n"
	use := func(body string) icbPkg { return icbPkg{"gno.land/r/demo/smuse", "0.10", imp + body} }
	runGapCases(t, []gapCase{
		{"call with own data", []icbPkg{lib, use(`var buf = make([]byte, 2)
func Do(cur realm) int { var bo smbin.ByteOrder = smbin.LittleEndian; bo.PutUint16(buf, 258); return int(bo.Uint16(buf)) }
`)}, "ok: (258 int)"},
		{"call with fresh data", []icbPkg{lib, use(`func Do(cur realm) int { b := make([]byte, 2); var bo smbin.ByteOrder = smbin.LittleEndian; bo.PutUint16(b, 3); return int(b[0]) }
`)}, "ok: (3 int)"},
		{"exported realm function takes the interface", []icbPkg{lib, use(`var buf = make([]byte, 2)
func Encode(bo smbin.ByteOrder) int { b := make([]byte, 2); bo.PutUint16(b, 5); return int(b[0]) }
func Do(cur realm) int { return Encode(smbin.LittleEndian) }
`)}, "ok: (5 int)"},
		{"read-only data refused", []icbPkg{lib, use(`var ro []byte
func Do(cur realm) int { var bo smbin.ByteOrder = smbin.LittleEndian; bo.PutUint16(ro, 1); return 0 }
`)}, "cannot pass or assign read-only value"},
		{"realm method with mut param refused (B1)", []icbPkg{lib, use(`type order struct{}
func (order) PutUint16(b mut []byte, v uint16) { b[0] = byte(v) }
func (order) Uint16(b []byte) uint16 { return 0 }
`)}, "Law B1"},
		{"realm function with mut param refused (B1)", []icbPkg{lib, use("func Put(b mut []byte) { b[0] = 1 }\n")}, "Law B1"},
		{"realm closure cannot write the data", []icbPkg{lib, use(`func Get() smbin.ByteOrder { return smbin.NewFuncOrder(func(b []byte, v uint16) { b[0] = byte(v) }) }
`)}, "cannot mutate read-only reference"},
	})
}

// Decision (b), run time: gno 0.9 realm code reached through the interface
// cannot write the 0.10 caller's data, stored or fresh, warm or cold.
func TestV3StdlibPlainIfaceMutParam09(t *testing.T) {
	lib := icbPkg{"gno.land/p/demo/smbin", "0.10", smBinLib}
	old := icbPkg{"gno.land/r/demo/smold", "0.9", `
import "gno.land/p/demo/smbin"
type order struct{}
func (order) PutUint16(b []byte, v uint16) { b[0] = byte(v) }
func (order) Uint16(b []byte) uint16 { return 0 }
func Get() smbin.ByteOrder { return order{} }
func GetF() smbin.ByteOrder { return smbin.NewFuncOrder(func(b []byte, v uint16) { b[0] = byte(v) }) }
`}
	vic := icbPkg{"gno.land/r/demo/smvic9", "0.10", `
import ("gno.land/p/demo/smbin"; "gno.land/r/demo/smold")
var buf = make([]byte, 2)
func Stored(cur realm) int { smold.Get().PutUint16(buf, 7); return int(buf[0]) }
func Fresh(cur realm) int { b := make([]byte, 2); smold.Get().PutUint16(b, 7); return int(b[0]) }
func StoredF(cur realm) int { smold.GetF().PutUint16(buf, 7); return int(buf[0]) }
func FreshF(cur realm) int { b := make([]byte, 2); smold.GetF().PutUint16(b, 7); return int(b[0]) }
func Lib(cur realm) int { smbin.LittleEndian.PutUint16(buf, 9); return int(buf[0]) }
func Read(cur realm) int { return int(buf[0]) }
`}
	const ro = "PANIC: gno.land/r/demo/smold's code was entered without crossing and is read-only"
	smWarmCold(t, []icbPkg{lib, old, vic}, []struct{ path, fn, want string }{
		{vic.path, "Stored", ro},
		{vic.path, "Fresh", ro},
		{vic.path, "StoredF", ro},
		{vic.path, "FreshF", ro},
		{vic.path, "Read", "(0 int)"},
		{vic.path, "Lib", "(9 int)"},
	})
}

// Decision (c): only a standard library writes its own variables after init;
// a /p/ package keeps them read-only.
func TestV3StdlibGlobalWriteUserPkgRefused(t *testing.T) {
	p := func(body string) icbPkg { return icbPkg{"gno.land/p/demo/smgw", "0.10", body} }
	const rand = "type Rand struct{ n int }\nfunc (r mut *Rand) Next() int { r.n++; return r.n }\nvar global = &Rand{}\n"
	runGapCases(t, []gapCase{
		{"assign", []icbPkg{p("var counter int\nfunc Bump() int { counter++; return counter }\n")}, "cannot mutate package global"},
		{"replace pointer", []icbPkg{p(rand + "func Seed() { global = &Rand{} }\n")}, "cannot mutate package global"},
		{"mut method on global", []icbPkg{p(rand + "func Next() int { return global.Next() }\n")}, "read-only"},
		{"write through field", []icbPkg{p(rand + "func Set() { global.n = 3 }\n")}, "cannot mutate read-only reference"},
		{"init may write", []icbPkg{p(rand + "func init() { global = &Rand{n: 1}; global.n++ }\n")}, "ok: deployed"},
	})
}
