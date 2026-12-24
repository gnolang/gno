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

// Runtime backstop for 0.9 interfaces (IfaceMethodUnknown): a 0.9 plain
// interface may hold a 0.10 value with mut-receiver methods; calls through it
// from 0.10 code run read-only (v3ROStrict) at run time, while a 0.9 realm
// keeps #6495's rules. (For 0.10 per-method `mut` interfaces, plain-interface
// writes are refused earlier at deploy time; see TestV3PerMethodMutInterfaces.)
func TestV3StdlibPlainIfaceMutRecv(t *testing.T) {
	iface09 := icbPkg{"gno.land/p/demo/smsort09", "0.9", `
type Interface interface {
	Len() int
	Less(i, j int) bool
	Swap(i, j int)
}
`}
	lib := icbPkg{"gno.land/p/demo/smsort", "0.10", `
import "gno.land/p/demo/smsort09"
type Interface = smsort09.Interface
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
func CallF(f func(i, j int)) { f(0, 1) }
`}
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
func DeferLocal(cur realm) int { var i smsort.Interface = smsort.IntSlice(data); f := i.Swap; defer f(0, 1); return 0 }
func Read(cur realm) int { return data[0] }
`}
	old := icbPkg{"gno.land/r/demo/smold9", "0.9", `
import "gno.land/p/demo/smsort"
var data = []int{2, 1}
func Call(cur realm) bool { a := data[0]; var i smsort.Interface = smsort.IntSlice(data); i.Swap(0, 1); return a != data[0] }
func Val(cur realm) bool { a := data[0]; var i smsort.Interface = smsort.IntSlice(data); smsort.CallF(i.Swap); return a != data[0] }
`}
	const roWrite = "PANIC: cannot modify object owned by another realm"
	const roStored = "PANIC: cannot modify read-only object"
	smWarmCold(t, []icbPkg{iface09, lib, vic, old}, []struct{ path, fn, want string }{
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
		{vic.path, "DeferLocal", roWrite},
		{old.path, "Call", "(true bool)"}, // gno 0.9 code in a 0.9 realm keeps #6495's rules
		{old.path, "Val", "(true bool)"},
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
`)}, "cannot take mut parameter"},
		{"realm function with mut param refused (B1)", []icbPkg{lib, use("func Put(b mut []byte) { b[0] = 1 }\n")}, "cannot take mut parameter"},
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
		{"assign", []icbPkg{p("var counter int\nfunc Bump() int { counter++; return counter }\n")}, "cannot mutate /p/ package variable"},
		{"replace pointer", []icbPkg{p(rand + "func Seed() { global = &Rand{} }\n")}, "cannot mutate /p/ package variable"},
		{"mut method on global", []icbPkg{p(rand + "func Next() int { return global.Next() }\n")}, "read-only"},
		{"write through field", []icbPkg{p(rand + "func Set() { global.n = 3 }\n")}, "cannot mutate read-only reference"},
		{"init may write", []icbPkg{p(rand + "func init() { global = &Rand{n: 1}; global.n++ }\n")}, "ok: deployed"},
	})
}

const smRevLib = `
import "gno.land/p/demo/smrev09"
type Interface = smrev09.Interface
type IntSlice []int
func (x IntSlice) Len() int { return len(x) }
func (x IntSlice) Less(i, j int) bool { return x[i] < x[j] }
func (x mut IntSlice) Swap(i, j int) { x[i], x[j] = x[j], x[i] }
type Pair struct{ A, B int }
func (p *Pair) Len() int { return 2 }
func (p *Pair) Less(i, j int) bool { return p.A < p.B }
func (p mut *Pair) Swap(i, j int) { p.A, p.B = p.B, p.A }
func Swap(data mut Interface) { data.Swap(0, 1) }
func SwapVal(data mut Interface) { f := data.Swap; f(0, 1) }
func SwapDefer(data mut Interface) { defer data.Swap(0, 1) }
type reverse struct{ Interface }
func (r *reverse) Less(i, j int) bool { return r.Interface.Less(j, i) }
func Reverse(data Interface) Interface { return &reverse{data} }
type Emb struct{ Interface }
type Emb2 struct{ Emb }
type MutEmb struct{ mut Interface }
type PEmb struct{ mut *Emb }
type Putter interface{ Put(b mut []int) }
type P0 struct{}
func (P0) Put(b mut []int) { b[0] = 7 }
type PutEmb struct{ Putter }
func Put(p Putter, b mut []int) { p.Put(b) }
`

// Runtime backstop for embedded plain 0.9 interfaces: a method reached through
// an embedded plain-interface field is a plain-interface call, even when the
// outer value is passed from 0.9 code into a 0.10 mut I.
func TestV3StdlibPlainIfaceEmbedded(t *testing.T) {
	iface09 := icbPkg{"gno.land/p/demo/smrev09", "0.9", `
type Interface interface {
	Len() int
	Less(i, j int) bool
	Swap(i, j int)
}
`}
	lib := icbPkg{"gno.land/p/demo/smrev", "0.10", smRevLib}
	vic := icbPkg{"gno.land/r/demo/smrvic", "0.10", `
import ("gno.land/p/demo/smrev"; "gno.land/p/demo/smrev9")
var data = []int{2, 1}
var Top = &smrev.Pair{A: 2, B: 1}
func View() smrev.Interface { return smrev.IntSlice(data) }
func RevArg(cur realm, s smrev.Interface) int { smrev9.SwapVia09(smrev.Reverse(s)); return data[0]*10 + Top.A }
func Rev(cur realm) int { smrev9.SwapVia09(smrev.Reverse(smrev.IntSlice(data))); return data[0] }
func RevPtr(cur realm) int { smrev9.SwapVia09(smrev.Reverse(Top)); return Top.A }
func Emb(cur realm) int { smrev9.SwapVia09(&smrev.Emb{smrev.IntSlice(data)}); return data[0] }
func Emb2(cur realm) int { smrev9.SwapVia09(&smrev.Emb2{smrev.Emb{smrev.IntSlice(data)}}); return data[0] }
func Nested(cur realm) int { smrev9.SwapVia09(&smrev.Emb{&smrev.Emb{smrev.IntSlice(data)}}); return data[0] }
func MutInPlain(cur realm) int { smrev9.SwapVia09(&smrev.Emb{&smrev.MutEmb{smrev.IntSlice(data)}}); return data[0] }
func PlainInMut(cur realm) int { smrev9.SwapPlainInMutVia09(smrev.IntSlice(data)); return data[0] }
func Val(cur realm) int { smrev9.SwapValVia09(smrev.Reverse(smrev.IntSlice(data))); return data[0] }
func Defer(cur realm) int { smrev9.SwapDeferVia09(smrev.Reverse(smrev.IntSlice(data))); return data[0] }
func MutVal(cur realm) bool { a := data[0]; smrev.SwapVal(smrev.IntSlice(data)); return a != data[0] }
func MutEmb(cur realm) bool { a := data[0]; smrev.Swap(&smrev.MutEmb{smrev.IntSlice(data)}); return a != data[0] }
func Emb9(cur realm) int { smrev9.SwapVia09(&smrev9.Emb9{smrev.IntSlice(data)}); return data[0] }
func PEmb(cur realm) int { smrev9.SwapVia09(&smrev.PEmb{&smrev.Emb{smrev.IntSlice(data)}}); return data[0] }
var buf = []int{0}
func PutEmb(cur realm) int { smrev.Put(&smrev.PutEmb{smrev.P0{}}, buf); return buf[0] }
`}
	// A 0.9 helper passing plain-embedded structs into 0.10 Swap (runtime backstop).
	lib9 := icbPkg{"gno.land/p/demo/smrev9", "0.9", `
import "gno.land/p/demo/smrev"
type Emb9 struct{ smrev.Interface }
func SwapVia09(data smrev.Interface) { smrev.Swap(data) }
func SwapValVia09(data smrev.Interface) { smrev.SwapVal(data) }
func SwapDeferVia09(data smrev.Interface) { smrev.SwapDefer(data) }
func SwapPlainInMutVia09(data smrev.Interface) { smrev.Swap(&smrev.MutEmb{&smrev.Emb{data}}) }
`}
	atk := icbPkg{"gno.land/r/demo/smratk", "0.10", `
import "gno.land/r/demo/smrvic"
func GoView(cur realm) int { return smrvic.RevArg(cross(cur), smrvic.View()) }
func GoPtr(cur realm) int { return smrvic.RevArg(cross(cur), smrvic.Top) }
`}
	atk9 := icbPkg{"gno.land/r/demo/smratk9", "0.9", `
import "gno.land/r/demo/smrvic"
func GoView(cur realm) int { return smrvic.RevArg(cross(cur), smrvic.View()) }
func GoPtr(cur realm) int { return smrvic.RevArg(cross(cur), smrvic.Top) }
`}
	// gno 0.9 code embedding the interface keeps 0.9's rules in a 0.9 realm.
	old := icbPkg{"gno.land/r/demo/smrold", "0.9", `
import "gno.land/p/demo/smrev"
var data = []int{2, 1}
type emb struct{ smrev.Interface }
func Emb(cur realm) bool { a := data[0]; smrev.Swap(&emb{smrev.IntSlice(data)}); return a != data[0] }
func LibEmb(cur realm) bool { a := data[0]; smrev.Swap(&smrev.Emb{smrev.IntSlice(data)}); return a != data[0] }
`}
	const roWrite = "PANIC: cannot modify object owned by another realm"
	smWarmCold(t, []icbPkg{iface09, lib, lib9, vic, atk, atk9, old}, []struct{ path, fn, want string }{
		{atk.path, "GoView", roWrite},
		{atk.path, "GoPtr", roWrite},
		{atk9.path, "GoView", roWrite},
		{atk9.path, "GoPtr", roWrite},
		{vic.path, "Rev", roWrite},
		{vic.path, "RevPtr", roWrite},
		{vic.path, "Emb", roWrite},
		{vic.path, "Emb2", roWrite},
		{vic.path, "Nested", roWrite},
		{vic.path, "MutInPlain", roWrite},
		{vic.path, "PlainInMut", roWrite},
		{vic.path, "Val", roWrite},
		{vic.path, "Defer", roWrite},
		{vic.path, "Emb9", roWrite}, // the field is plain, whoever declares the struct
		{vic.path, "PEmb", roWrite}, // the last field walked decides, not the first
		{old.path, "Emb", "(true bool)"},
		{old.path, "LibEmb", roWrite},       // a 0.10 library's embed is plain in a 0.9 realm too
		{vic.path, "PutEmb", "(7 int)"},     // a receiver carrying no write keeps the caller's mode
		{vic.path, "MutVal", "(true bool)"}, // a mut I method value writes (scoped)
		{vic.path, "MutEmb", "(true bool)"}, // an embedded mut I field writes
	})
}

// A value receiver with mut fields carries write access (D3): reached through
// a plain 0.9 interface it keeps ATTR_V3_RO_IF_VALUE, even in its own realm.
func TestV3StdlibPlainIfaceValueRecvMutField(t *testing.T) {
	iface09 := icbPkg{"gno.land/p/demo/smbump09", "0.9", `
type Bumper interface{ Bump() }
`}
	lib := icbPkg{"gno.land/p/demo/smbump", "0.10", `
import "gno.land/p/demo/smbump09"
type Bumper = smbump09.Bumper
func Run(b Bumper) { b.Bump() }
func RunDefer(b Bumper) { defer b.Bump() }
func RunMut(b mut Bumper) { b.Bump() }
`}
	lib9 := icbPkg{"gno.land/p/demo/smbump9", "0.9", `
import "gno.land/p/demo/smbump"
type Wrap struct{ smbump.Bumper }
func RunMutVia09(b smbump.Bumper) { smbump.RunMut(&Wrap{b}) }
`}
	bank := icbPkg{"gno.land/r/demo/smbank", "0.10", `
import ("gno.land/p/demo/smbump"; "gno.land/p/demo/smbump9")
type acct struct{ n int }
type handle struct{ p mut *acct }
func (h handle) Bump() { h.p.n += 100 }
type handleA [1]mut *acct
func (h handleA) Bump() { h[0].n += 100 }
type inner struct{ p mut *acct }
type handleN struct{ in inner }
func (h handleN) Bump() { h.in.p.n += 100 }
var treasury = &acct{n: 1}
var hb smbump.Bumper = handle{p: treasury}
var ha smbump.Bumper = handleA{treasury}
var hn smbump.Bumper = handleN{inner{p: treasury}}
func H() smbump.Bumper { return hb }
func HA() smbump.Bumper { return ha }
func HN() smbump.Bumper { return hn }
func Apply(cur realm, b smbump.Bumper) int { b.Bump(); return treasury.n }
func ApplyLib(cur realm, b smbump.Bumper) int { smbump.Run(b); return treasury.n }
func ApplyLibDefer(cur realm, b smbump.Bumper) int { smbump.RunDefer(b); return treasury.n }
func ApplyVal(cur realm, b smbump.Bumper) int { f := b.Bump; f(); return treasury.n }
func ApplyDefer(cur realm, b smbump.Bumper) int { func() { defer b.Bump() }(); return treasury.n }
func Own(cur realm) int { hb.Bump(); return treasury.n }
func Wrapped(cur realm) int { smbump9.RunMutVia09(hb); return treasury.n }
func Direct(cur realm) bool { a := treasury.n; handle{p: treasury}.Bump(); return a != treasury.n }
`}
	atk := icbPkg{"gno.land/r/demo/smbatk", "0.10", `
import "gno.land/r/demo/smbank"
func Go(cur realm) int { return smbank.Apply(cross(cur), smbank.H()) }
func GoA(cur realm) int { return smbank.Apply(cross(cur), smbank.HA()) }
func GoN(cur realm) int { return smbank.Apply(cross(cur), smbank.HN()) }
func GoLib(cur realm) int { return smbank.ApplyLib(cross(cur), smbank.H()) }
func GoLibDefer(cur realm) int { return smbank.ApplyLibDefer(cross(cur), smbank.H()) }
func GoVal(cur realm) int { return smbank.ApplyVal(cross(cur), smbank.H()) }
func GoDefer(cur realm) int { return smbank.ApplyDefer(cross(cur), smbank.H()) }
`}
	const ro = "PANIC: cannot modify read-only object"
	smWarmCold(t, []icbPkg{iface09, lib, lib9, bank, atk}, []struct{ path, fn, want string }{
		{atk.path, "Go", ro},
		{atk.path, "GoA", ro},
		{atk.path, "GoN", ro},
		{atk.path, "GoLib", ro},
		{atk.path, "GoLibDefer", ro},
		{atk.path, "GoVal", ro},
		{atk.path, "GoDefer", ro},
		{bank.path, "Own", ro},
		{bank.path, "Wrapped", ro},           // mut I via 0.9 wrap, then an embedded plain one
		{bank.path, "Direct", "(true bool)"}, // a direct own-realm call keeps the caller's mode
	})
}

// A plain 0.9 interface call never writes, whatever package declares the value
// receiver with mut fields (D3); a direct call or mut I still writes.
func TestV3StdlibPlainIfaceValueRecvLibDeclared(t *testing.T) {
	iface09 := icbPkg{"gno.land/p/demo/smhnd09", "0.9", `
type Bumper interface{ Bump() }
`}
	lib := icbPkg{"gno.land/p/demo/smhnd", "0.10", `
import "gno.land/p/demo/smhnd09"
type Bumper = smhnd09.Bumper
type Acct struct{ N int }
type Handle struct{ P mut *Acct }
func (h Handle) Bump() { h.P.N += 100 }
type HandleA [1]mut *Acct
func (h HandleA) Bump() { h[0].N += 100 }
func Run(b Bumper) { b.Bump() }
func RunVal(b Bumper) { f := b.Bump; f() }
func RunDefer(b Bumper) { defer b.Bump() }
func RunMut(b mut Bumper) { b.Bump() }
`}
	lib9 := icbPkg{"gno.land/p/demo/smhnd9", "0.9", `
import "gno.land/p/demo/smhnd"
type Emb struct{ smhnd.Bumper }
func RunMutEmb(b smhnd.Bumper) { smhnd.RunMut(&Emb{b}) }
`}
	stdl := icbPkg{"smhndstd", "0.10", `
import "gno.land/p/demo/smhnd09"
type Bumper = smhnd09.Bumper
type Acct struct{ N int }
type Handle struct{ P mut *Acct }
func (h Handle) Bump() { h.P.N += 100 }
`}
	bank := icbPkg{"gno.land/r/demo/smhbank", "0.10", `
import ("gno.land/p/demo/smhnd"; "gno.land/p/demo/smhnd9"; "smhndstd")
var t2 = &smhnd.Acct{N: 1}
var t3 = &smhndstd.Acct{N: 1}
var hp smhnd.Bumper = smhnd.Handle{P: t2}
var ha smhnd.Bumper = smhnd.HandleA{t2}
var hs smhndstd.Bumper = smhndstd.Handle{P: t3}
var Pub smhnd.Bumper = smhnd.Handle{P: t2}
func HP() smhnd.Bumper { return hp }
func HA() smhnd.Bumper { return ha }
func HS() smhndstd.Bumper { return hs }
func Apply(cur realm, b smhnd.Bumper) { b.Bump() }
func ApplyStd(cur realm, b smhndstd.Bumper) { b.Bump() }
func ApplyVal(cur realm, b smhnd.Bumper) { f := b.Bump; f() }
func ApplyDefer(cur realm, b smhnd.Bumper) { func() { defer b.Bump() }() }
func ApplyLib(cur realm, b smhnd.Bumper) { smhnd.Run(b) }
func ApplyLibVal(cur realm, b smhnd.Bumper) { smhnd.RunVal(b) }
func ApplyLibDefer(cur realm, b smhnd.Bumper) { smhnd.RunDefer(b) }
func ApplyLibEmb(cur realm, b smhnd.Bumper) { smhnd9.RunMutEmb(b) }
func Own(cur realm) int { hp.Bump(); return t2.N }
func Direct(cur realm) bool { a := t2.N; smhnd.Handle{P: t2}.Bump(); return a != t2.N }
func Mut(cur realm) bool { a := t2.N; var h mut *smhnd.Handle = &smhnd.Handle{P: t2}; smhnd.RunMut(h); return a != t2.N }
func Read(cur realm) int { return t2.N*1000 + t3.N }
`}
	atk := icbPkg{"gno.land/r/demo/smhatk", "0.10", `
import "gno.land/r/demo/smhbank"
func GoP(cur realm) int { smhbank.Apply(cross(cur), smhbank.HP()); return 0 }
func GoA(cur realm) int { smhbank.Apply(cross(cur), smhbank.HA()); return 0 }
func GoPub(cur realm) int { smhbank.Apply(cross(cur), smhbank.Pub); return 0 }
func GoStd(cur realm) int { smhbank.ApplyStd(cross(cur), smhbank.HS()); return 0 }
func GoVal(cur realm) int { smhbank.ApplyVal(cross(cur), smhbank.HP()); return 0 }
func GoDefer(cur realm) int { smhbank.ApplyDefer(cross(cur), smhbank.HP()); return 0 }
func GoLib(cur realm) int { smhbank.ApplyLib(cross(cur), smhbank.HP()); return 0 }
func GoLibVal(cur realm) int { smhbank.ApplyLibVal(cross(cur), smhbank.HP()); return 0 }
func GoLibDefer(cur realm) int { smhbank.ApplyLibDefer(cross(cur), smhbank.HP()); return 0 }
func GoLibEmb(cur realm) int { smhbank.ApplyLibEmb(cross(cur), smhbank.HP()); return 0 }
`}
	const roWrite = "PANIC: cannot modify object owned by another realm"
	const roStored = "PANIC: cannot modify read-only object"
	smWarmCold(t, []icbPkg{iface09, lib, lib9, stdl, bank, atk}, []struct{ path, fn, want string }{
		{atk.path, "GoP", roWrite},
		{atk.path, "GoA", roWrite},
		{atk.path, "GoPub", roWrite},
		{atk.path, "GoStd", roStored},
		{atk.path, "GoVal", roWrite},
		{atk.path, "GoDefer", roWrite},
		{atk.path, "GoLib", roWrite},
		{atk.path, "GoLibVal", roWrite},
		{atk.path, "GoLibDefer", roWrite},
		{atk.path, "GoLibEmb", roWrite},
		{bank.path, "Own", roWrite},
		{bank.path, "Read", "(1001 int)"},
		{bank.path, "Direct", "(true bool)"},
		{bank.path, "Mut", "(true bool)"},
	})
}

// A struct value receiver with mut fields reached through a non-mut embedded
// pointer does not satisfy a plain interface either: gno 0.9 code builds one.
func TestV3StdlibPlainIfaceValueRecvViaPointer(t *testing.T) {
	lib := icbPkg{"gno.land/p/demo/smvp", "0.10", `
type T struct{ F int }
type S struct{ P mut *T }
func (s S) Poke() { s.P.F = 9 }
type O struct{ *S }
type I interface{ Poke() }
`}
	old := icbPkg{"gno.land/p/demo/smvpold", "0.9", `
import "gno.land/p/demo/smvp"
func Get() any { return smvp.O{&smvp.S{P: &smvp.T{}}} }
`}
	use := func(body string) icbPkg {
		return icbPkg{"gno.land/r/demo/smvpuse", "0.10", "import (\"gno.land/p/demo/smvp\"; \"gno.land/p/demo/smvpold\")\n" + body}
	}
	runGapCases(t, []gapCase{
		{"assert", []icbPkg{lib, old, use("func Do(cur realm) bool { _, ok := smvpold.Get().(smvp.I); return ok }\n")}, "ok: (false bool)"},
		{"type switch", []icbPkg{lib, old, use("func Do(cur realm) bool { switch smvpold.Get().(type) { case smvp.I: return true }; return false }\n")}, "ok: (false bool)"},
	})
}

// results09 must not promote `.uverse.error` to `mut error`: otherwise reusing
// `err` across a 0.9 call and a 0.10 call fails to deploy.
func TestV3Results09ErrorNotMut(t *testing.T) {
	lib09 := icbPkg{"gno.land/p/demo/err09", "0.9", `
type myErr struct{ msg string }
func (e *myErr) Error() string { return e.msg }
type E = error
func Parse(s string) (string, error) { return s, &myErr{s} }
func ParseAlias(s string) (string, E) { return s, &myErr{s} }
`}
	lib10 := icbPkg{"gno.land/p/demo/err10", "0.10", `
type MyErr struct{ Msg string }
func (e *MyErr) Error() string { return e.Msg }
func Compile(s string) (string, error) { return s, &MyErr{s} }
`}
	runGapCases(t, []gapCase{
		{"reuse err across 0.9 then 0.10", []icbPkg{lib09, lib10, {
			"gno.land/r/demo/err09u1", "0.10", `
import ("gno.land/p/demo/err09"; "gno.land/p/demo/err10")
func Do(cur realm) string {
	a, err := err09.Parse("a")
	b, err := err10.Compile(a)
	if err != nil {
		return b + ":" + err.Error()
	}
	return b
}`}}, `ok: ("a:a" string)`},
		{"reuse alias E across 0.9 then 0.10", []icbPkg{lib09, lib10, {
			"gno.land/r/demo/err09u2", "0.10", `
import ("gno.land/p/demo/err09"; "gno.land/p/demo/err10")
func Do(cur realm) string {
	a, err := err09.ParseAlias("x")
	b, err := err10.Compile(a)
	if err != nil {
		return b + ":" + err.Error()
	}
	return b
}`}}, `ok: ("x:x" string)`},
		{"cannot assert mut *MyErr on 0.9 error", []icbPkg{lib09, lib10, {
			"gno.land/r/demo/err09u3", "0.10", `
import ("gno.land/p/demo/err09"; "gno.land/p/demo/err10")
func Do(cur realm) int {
	_, err := err09.Parse("a")
	_ = err.(mut *err10.MyErr)
	return 1
}`}}, "cannot perform mutable type assertion"},
	})
}

// A 0.9 library calling a 0.10 mut-receiver method through a 0.9 plain
// interface (such as p/nt/ufmt calling strings.Builder.Write via io.Writer)
// runs stored-only read-only (v3ROStoredOnly) in a 0.10 realm: fresh local
// objects succeed (with R2.5 taint), stored realm objects panic, and nested
// strict/stored-only/cross-realm/defer/recover cases preserve their invariants.
func TestV3PlainIface09CallerStoredOnly(t *testing.T) {
	iface09 := icbPkg{"gno.land/p/demo/pi09i", "0.9", `
type OldWriter interface {
	Write(s string)
}
type OldRunner interface {
	Run()
}
`}
	b10 := icbPkg{"gno.land/p/demo/pi10b", "0.10", `
import "gno.land/p/demo/pi09i"
type Writer interface {
	mut Write(s string)
}
type Builder struct {
	buf string
}
func New() mut *Builder { return &Builder{} }
func (b mut *Builder) Write(s string) { b.buf += s }
func (b *Builder) String() string { return b.buf }
type W10 struct{ Writer }
type Cell struct{ P mut *any }
func (c mut *Cell) Write(s string) { *c.P = nil }
func WritePlain10(w pi09i.OldWriter, s string) { w.Write(s) }
func WriteMut10(w mut Writer, s string) { w.Write(s) }
func CallPlainFn10(f func(string), s string) { f(s) }
func CallStrictThen09(w Writer, fn scoped func()) {
	defer func() { _ = recover() }()
	fn()
}
`}
	u09 := icbPkg{"gno.land/p/demo/pi09u", "0.9", `
import "gno.land/p/demo/pi10b"
type W09 struct{ pi10b.Writer }
func Fprintf(w pi10b.Writer, s string) { w.Write(s) }
func FprintfDefer(w pi10b.Writer, s string) { defer w.Write(s) }
func Printf(s string) string {
	var out pi10b.Builder
	Fprintf(&out, s)
	return out.String()
}
func Emb09Fresh(s string) string {
	var out pi10b.Builder
	w := W09{Writer: &out}
	w.Write(s)
	return out.String()
}
func Emb09On(w pi10b.Writer, s string) {
	e := W09{Writer: w}
	e.Write(s)
}
func Emb10BoxedFresh(s string) string {
	var out pi10b.Builder
	var w pi10b.Writer = pi10b.W10{Writer: &out}
	w.Write(s)
	return out.String()
}
func Emb10DirectFresh(s string) string {
	var out pi10b.Builder
	e := pi10b.W10{Writer: &out}
	e.Write(s)
	return out.String()
}
func Emb10DirectOn(w pi10b.Writer, s string) {
	e := pi10b.W10{Writer: w}
	e.Write(s)
}
func MethodVal09(w pi10b.Writer, s string) {
	f := w.Write
	f(s)
}
func BindWrite(w pi10b.Writer) func(string) { return w.Write }
func CallFn(f func(string), s string) { f(s) }
func NestedStrictInStored(w pi10b.Writer, s string) {
	// Outer is 0.9 plain iface -> v3ROStoredOnly; call a 0.10 plain-iface
	// writer on a fresh builder inside and recover, then verify outer still
	// blocks stored writes afterwards.
	func() {
		defer func() { _ = recover() }()
		pi10b.WritePlain10(w, s)
	}()
	w.Write(s)
}
func WriteMut10Via09(w pi10b.Writer, s string) {
	pi10b.WriteMut10(w, s)
}
`}
	// Helper type implementing Writer whose Write invokes a callback, so we can
	// test nesting v3ROStrict -> v3ROStoredOnly and v3ROStoredOnly -> v3ROStrict.
	nestLib := icbPkg{"gno.land/p/demo/pi10n", "0.10", `
import ("gno.land/p/demo/pi09i"; "gno.land/p/demo/pi10b"; "gno.land/p/demo/pi09u")
type Runner = pi09i.OldRunner
type StrictOuter struct {
	target mut *pi10b.Builder
}
func NewStrictOuter(b mut *pi10b.Builder) mut *StrictOuter { return &StrictOuter{target: b} }
func (s mut *StrictOuter) Run() {
	// Entered via 0.10 plain 0.9 Runner -> v3ROStrict. Calling 0.9 ufmt.Fprintf on
	// pre-existing fresh target must STAY strict (must panic, not downgrade!).
	pi09u.Fprintf(s.target, "pwn")
}
func RunPlain(r Runner) { r.Run() }

type StoredOuter struct {
	target    mut *pi10b.Builder
	storedBuf mut *pi10b.Builder
	writeStored bool
}
func NewStoredOuter(b, stored mut *pi10b.Builder, writeStored bool) mut *StoredOuter {
	return &StoredOuter{target: b, storedBuf: stored, writeStored: writeStored}
}
func (s mut *StoredOuter) Write(x string) {
	// Entered via 0.9 pi09u.Fprintf -> v3ROStoredOnly.
	// Inner 0.10 plain-iface call upgrades to v3ROStrict and panics on fresh target;
	// recover() must restore v3ROStoredOnly so:
	//  - direct concrete *Builder fresh write succeeds (proves not stuck in v3ROStrict), and
	//  - direct concrete *Builder stored write (NO interface call!) still panics (proves not dropped to v3RONone).
	var got any
	func() {
		defer func() { got = recover() }()
		pi10b.WritePlain10(s.target, "inner")
	}()
	msg, _ := got.(string)
	const wantPrefix = "cannot modify object owned by another realm"
	if len(msg) < len(wantPrefix) || msg[:len(wantPrefix)] != wantPrefix {
		panic("expected v3ROStrict panic, got: " + msg)
	}
	if s.writeStored {
		s.storedBuf.Write(x)
		return
	}
	s.target.Write(x)
}
`}
	vic := icbPkg{"gno.land/r/demo/pi10vic", "0.10", `
import (
	"gno.land/p/demo/pi09i"
	"gno.land/p/demo/pi10b"
	"gno.land/p/demo/pi09u"
	"gno.land/p/demo/pi10n"
)
var saved = pi10b.New()
var kept *pi10b.Builder
var keptVal pi10b.Builder

type ownSneaky struct{ v string }
func (o mut *ownSneaky) Write(s string) { o.v += s }
var ownSaved = &ownSneaky{v: "ok"}

func SavedRO() *pi10b.Builder { return saved }
func OwnRO() pi10b.Writer { return ownSaved }

func UfmtPrintf(cur realm) string { return pi09u.Printf("hello") }
func UfmtFprintfFresh(cur realm) string {
	var b pi10b.Builder
	pi09u.Fprintf(&b, "world")
	return b.String()
}
func UfmtDeferFresh(cur realm) string {
	var b pi10b.Builder
	pi09u.FprintfDefer(&b, "def")
	return b.String()
}
func Emb09Fresh(cur realm) string { return pi09u.Emb09Fresh("emb") }
func Emb09Stored(cur realm) string { pi09u.Emb09On(saved, "bad"); return saved.String() }
func Emb10BoxedFresh(cur realm) string { return pi09u.Emb10BoxedFresh("bad") }
func Emb10DirectFresh(cur realm) string { return pi09u.Emb10DirectFresh("dir") }
func Emb10DirectStored(cur realm) string { pi09u.Emb10DirectOn(saved, "bad"); return saved.String() }
func MethodVal09Fresh(cur realm) string {
	var b pi10b.Builder
	pi09u.MethodVal09(&b, "mv")
	return b.String()
}
func MethodVal09Stored(cur realm) string { pi09u.MethodVal09(saved, "bad"); return saved.String() }
func MethodVal10BoundCalledBy09(cur realm) string {
	b := pi10b.New()
	var w pi09i.OldWriter = b
	f := w.Write
	pi09u.CallFn(f, "bad")
	return b.String()
}
func FprintfStored(cur realm) string { pi09u.Fprintf(saved, "bad"); return saved.String() }
func DeferStored(cur realm) string { pi09u.FprintfDefer(saved, "bad"); return saved.String() }
func PersistTainted(cur realm) string {
	b := pi10b.New()
	pi09u.Fprintf(b, "tainted")
	kept = b
	return b.String()
}
func PersistReplacedHeapItem(cur realm) string {
	var b pi10b.Builder
	pi09u.Fprintf(&b, "a")
	b = pi10b.Builder{}
	pi09u.Fprintf(&b, "b")
	keptVal = b
	return b.String()
}
func Call10MutIfaceOn09EmbedFresh(cur realm) string {
	b := pi10b.New()
	pi09u.WriteMut10Via09(pi09u.W09{Writer: b}, "bad")
	return b.String()
}
func CyclicPointerCell(cur realm) bool {
	var a, b any
	a = &b
	b = &a
	pi09u.Fprintf(&pi10b.Cell{P: &a}, "x")
	return a == nil
}
func RenderPrintf() string { return pi09u.Printf("ro") }
func RenderFprintf(b *pi10b.Builder) { pi09u.Fprintf(b, "pwn") }
func LocalRenderPrintf(cur realm) string { return RenderPrintf() }
func LocalRenderFprintfFresh(cur realm) string {
	b := pi10b.New()
	RenderFprintf(b)
	return b.String()
}
func StrictDoesNotDowngrade(cur realm) string {
	b := pi10b.New()
	var r pi10n.Runner = pi10n.NewStrictOuter(b)
	pi10n.RunPlain(r)
	return b.String()
}
func StoredUpgradesAndRestores(cur realm) string {
	b := pi10b.New()
	o := pi10n.NewStoredOuter(b, saved, false)
	pi09u.Fprintf(o, "ok")
	return b.String()
}
func StoredUpgradesRestoresDirectStoredPanics(cur realm) string {
	b := pi10b.New()
	o := pi10n.NewStoredOuter(b, saved, true)
	pi09u.Fprintf(o, "bad")
	return b.String()
}
func StoredUpgradesStillBlocksStored(cur realm) string {
	pi09u.NestedStrictInStored(saved, "bad")
	return saved.String()
}
func CrossStampFresh(cur realm, b *pi10b.Builder) {
	pi09u.Fprintf(b, "steal")
}
func ReadSaved(cur realm) string { return saved.String() + "|" + ownSaved.v }
`}
	// Cross-realm 0.9 caller (Claude condition 2B) + 0.10 caller passing fresh
	// crossing-stamped Builder.
	r09 := icbPkg{"gno.land/r/demo/pi09r", "0.9", `
import (
	"gno.land/p/demo/pi09u"
	"gno.land/p/demo/pi10b"
	"gno.land/r/demo/pi10vic"
)
var r09Saved = pi10b.New()
func WriteSaved(cur realm) {
	var w pi10b.Writer = pi10vic.SavedRO()
	w.Write("pwn")
}
func WriteOwn(cur realm) {
	var w pi10b.Writer = pi10vic.OwnRO()
	w.Write("pwn")
}
func Call10MutIfaceOn09EmbedSaved(cur realm) bool {
	before := len(r09Saved.String())
	pi10b.WriteMut10(pi09u.W09{Writer: r09Saved}, "ok")
	return len(r09Saved.String()) == before+2
}
func Call10MutIfaceOn10EmbedSaved(cur realm) string {
	pi10b.WriteMut10(pi10b.W10{Writer: r09Saved}, "pwn")
	return r09Saved.String()
}
func CrossRenderPrintf(cur realm) string { return pi10vic.RenderPrintf() }
func CrossRenderFprintfFresh(cur realm) string {
	b := pi10b.New()
	pi10vic.RenderFprintf(b)
	return b.String()
}
`}
	r10 := icbPkg{"gno.land/r/demo/pi10r2", "0.10", `
import (
	"gno.land/p/demo/pi10b"
	"gno.land/r/demo/pi10vic"
)
func PassFresh(cur realm) string {
	b := pi10b.New()
	pi10vic.CrossStampFresh(cross(cur), b)
	return b.String()
}
`}
	const roLib = "PANIC: cannot modify object owned by another realm"
	const roUncrossed = "entered without crossing and is read-only"
	pkgs := []icbPkg{iface09, b10, u09, nestLib, vic, r09, r10}
	smWarmCold(t, pkgs, []struct{ path, fn, want string }{
		{vic.path, "UfmtPrintf", `("hello" string)`},
		{vic.path, "UfmtFprintfFresh", `("world" string)`},
		{vic.path, "UfmtDeferFresh", `("def" string)`},
		{vic.path, "Emb09Fresh", `("emb" string)`},
		{vic.path, "Emb09Stored", roLib},
		{vic.path, "Emb10BoxedFresh", roLib},
		{vic.path, "Emb10DirectFresh", `("dir" string)`},
		{vic.path, "Emb10DirectStored", roLib},
		{vic.path, "MethodVal09Fresh", `("mv" string)`},
		{vic.path, "MethodVal09Stored", "is read-only here"},
		{vic.path, "MethodVal10BoundCalledBy09", "is read-only here"},
		{vic.path, "FprintfStored", roLib},
		{vic.path, "DeferStored", roLib},
		{vic.path, "StrictDoesNotDowngrade", roLib},
		{vic.path, "StoredUpgradesAndRestores", `("ok" string)`},
		{vic.path, "StoredUpgradesRestoresDirectStoredPanics", roLib},
		{vic.path, "StoredUpgradesStillBlocksStored", roLib},
		{r09.path, "WriteSaved", roLib},
		{r09.path, "WriteOwn", roUncrossed},
		{r09.path, "Call10MutIfaceOn09EmbedSaved", "(true bool)"},
		{r09.path, "Call10MutIfaceOn10EmbedSaved", roLib},
		{vic.path, "Call10MutIfaceOn09EmbedFresh", roLib},
		{vic.path, "CyclicPointerCell", "(true bool)"},
		{r09.path, "CrossRenderPrintf", `("ro" string)`},
		{r09.path, "CrossRenderFprintfFresh", roLib},
		{vic.path, "LocalRenderPrintf", `("ro" string)`},
		{vic.path, "LocalRenderFprintfFresh", roLib},
		{r10.path, "PassFresh", roLib},
		{vic.path, "ReadSaved", `("|ok" string)`},
	})
	// PersistTainted and PersistReplacedHeapItem mutate globals before
	// FinalizeTransaction panics; run each in its own store so the
	// un-rolled-back warm cache doesn't carry uncommitted globals.
	smWarmCold(t, pkgs, []struct{ path, fn, want string }{
		{vic.path, "PersistTainted", "an object written by read-only code would be stored"},
	})
	smWarmCold(t, pkgs, []struct{ path, fn, want string }{
		{vic.path, "PersistReplacedHeapItem", "an object written by read-only code would be stored"},
	})
}

// Pin Claude's MutSlice interface attack: a `mut *MutSlice` pointing at a
// non-mut `MutSlice` copy must NOT satisfy a `mut` interface whose method has
// a `mut MutSlice` receiver.
func TestV3MutSlicePtrCannotSatisfyMutRecvIface(t *testing.T) {
	lib := icbPkg{"gno.land/p/demo/msatk", "0.10", `
type MutSlice []mut *int
func (m mut MutSlice) Poke() { *m[0] = 666 }
type Poker interface { Poke() }
type Holder struct{ S MutSlice }
`}
	vic := icbPkg{"gno.land/r/demo/msatkv", "0.10", `
import "gno.land/p/demo/msatk"
var secret = 42
var h = &msatk.Holder{S: msatk.MutSlice{&secret}}
func roH() *msatk.Holder { return h }
func TryAssert(cur realm) bool {
	var s msatk.MutSlice = roH().S
	var ma mut any = &s
	p, ok := ma.(mut msatk.Poker)
	if ok {
		p.Poke()
	}
	return ok
}
func Read(cur realm) int { return secret }
`}
	smWarmCold(t, []icbPkg{lib, vic}, []struct{ path, fn, want string }{
		{vic.path, "TryAssert", "(false bool)"},
		{vic.path, "Read", "(42 int)"},
	})
}
