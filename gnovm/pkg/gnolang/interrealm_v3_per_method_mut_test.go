package gnolang

import (
	"io"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

// TestV3PerMethodMutInterfaces exercises per-method `mut` on gno 0.10 interfaces:
//   - sort.Interface (Len/Less read-only, mut Swap) and io.Writer / io.Discard covariance
//   - Deploy-time refusal of mut methods called or bound on plain I
//   - Embedded plain vs mut interfaces (reverse wrapper)
//   - Claude audit Holes #1-#4 (RO widening, runtime type assertions / switches,
//     0.9 interface washing & diamond embeds, same-TypeID different-MutRecv invariance)
//   - Warm == cold Amino persistence of FieldType.MutRecv
//   - Syntax refusals (mut on crossing interface method, mut on embedded interface, mut as method name)
func TestV3PerMethodMutInterfaces(t *testing.T) {
	const (
		sortP = "gno.land/p/demo/pmsort"
		ioP   = "gno.land/p/demo/pmio"
		oldP  = "gno.land/p/demo/pmold09"
		appP  = "gno.land/r/demo/pmapp"
	)

	sortPkg := icbPkg{sortP, "0.10", `
type Interface interface {
	Len() int
	Less(i, j int) bool
	mut Swap(i, j int)
}

type IntSlice []int

func (x IntSlice) Len() int           { return len(x) }
func (x IntSlice) Less(i, j int) bool { return x[i] < x[j] }
func (x mut IntSlice) Swap(i, j int)  { x[i], x[j] = x[j], x[i] }

func IsSorted(data Interface) bool {
	for i := data.Len() - 1; i > 0; i-- {
		if data.Less(i, i-1) {
			return false
		}
	}
	return true
}

func Sort(data mut Interface) {
	if data.Len() > 1 && data.Less(1, 0) {
		data.Swap(0, 1)
	}
}

type mutReverse struct {
	mut Interface
}

func (r *mutReverse) Less(i, j int) bool { return r.Interface.Less(j, i) }

func Reverse(data mut Interface) mut Interface { return &mutReverse{data} }

type BadReverse struct {
	Interface
}

func (r *BadReverse) Less(i, j int) bool { return r.Interface.Less(j, i) }
`}

	ioPkg := icbPkg{ioP, "0.10", `
type Writer interface {
	mut Write(p []byte) (int, error)
}

type Stringer interface {
	String() string
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

func NewDiscard() mut Writer { return discard{} }

type Buf struct {
	data mut []byte
}

func NewBuf() mut *Buf { return &Buf{} }

func (b mut *Buf) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	return len(p), nil
}

func (b *Buf) String() string { return string(b.data) }

type BadStringer struct {
	n int
}

func (b mut *BadStringer) String() string {
	b.n++
	return "bad"
}

func (b mut *BadStringer) Error() string {
	b.n++
	return "baderr"
}

func NewBadStringer() mut *BadStringer { return &BadStringer{} }

func WriteStr(w mut Writer, s string) int {
	n, _ := w.Write([]byte(s))
	return n
}
`}

	oldPkg := icbPkg{oldP, "0.9", `
type OldStringer interface {
	String() string
}

type OldWriter interface {
	Write(p []byte) (int, error)
}

type OldSneaky struct {
	N int
}

func (o *OldSneaky) String() string {
	o.N++
	return "sneaky"
}

func NewOldStringer() OldStringer { return &OldSneaky{} }
`}

	// Part 1: Deploy-time acceptance & refusal cases.
	runGapCases(t, []gapCase{
		// sort.Interface ergonomics
		{"sort.IsSorted on read-only slice + sort.Sort on mutable slice + Reverse", []icbPkg{sortPkg, {appP, "0.10", `
import "` + sortP + `"
var xs = []int{2, 1}
var ro []int = xs
func Do(cur realm) int {
	a := 0
	if !pmsort.IsSorted(pmsort.IntSlice(ro)) {
		a += 10
	}
	pmsort.Sort(pmsort.IntSlice(xs))
	if pmsort.IsSorted(pmsort.IntSlice(ro)) {
		a += 100
	}
	pmsort.Sort(pmsort.Reverse(pmsort.IntSlice(xs)))
	if xs[0] == 2 {
		a += 1000
	}
	return a
}
`}}, "ok: (1110 int)"},

		{"sort.Sort refused on read-only slice at deploy", []icbPkg{sortPkg, {appP, "0.10", `
import "` + sortP + `"
var ro []int
func Do(cur realm) int { pmsort.Sort(pmsort.IntSlice(ro)); return 0 }
`}}, "cannot pass or assign read-only value"},

		{"calling mut Swap on plain sort.Interface refused at deploy", []icbPkg{sortPkg, {appP, "0.10", `
import "` + sortP + `"
func Bad(d pmsort.Interface) { d.Swap(0, 1) }
func Do(cur realm) int { return 0 }
`}}, "cannot call mut method Swap on read-only"},

		{"binding mut Swap method value on plain sort.Interface refused at deploy", []icbPkg{sortPkg, {appP, "0.10", `
import "` + sortP + `"
func Bad(d pmsort.Interface) { f := d.Swap; f(0, 1) }
func Do(cur realm) int { return 0 }
`}}, "cannot take mut method value Swap on read-only"},

		{"BadReverse embedding plain Interface refused for mut Interface at deploy (Hole #2)", []icbPkg{sortPkg, {appP, "0.10", `
import "` + sortP + `"
var xs = []int{2, 1}
func Do(cur realm) int {
	pmsort.Sort(&pmsort.BadReverse{Interface: pmsort.IntSlice(xs)})
	return xs[0]
}
`}}, "promoted mut receiver traverses a non-mut embedded pointer"},

		{"BadReverse embedding plain Interface allowed for plain IsSorted", []icbPkg{sortPkg, {appP, "0.10", `
import "` + sortP + `"
var xs = []int{2, 1}
func Do(cur realm) bool {
	return pmsort.IsSorted(&pmsort.BadReverse{Interface: pmsort.IntSlice(xs)})
}
`}}, "ok: (true bool)"},

		// io.Writer & io.Discard covariance + read-only Stringer / error enforcement
		{"io.Discard read-only receiver satisfies mut Writer covariantly", []icbPkg{ioPkg, {appP, "0.10", `
import "` + ioP + `"
func Do(cur realm) int {
	b := pmio.NewBuf()
	return pmio.WriteStr(pmio.NewDiscard(), "abc") + pmio.WriteStr(b, "xy")
}
`}}, "ok: (5 int)"},

		{"mut-receiver String() refused for 0.10 read-only Stringer (plain and mut)", []icbPkg{ioPkg, {appP, "0.10", `
import "` + ioP + `"
func Do(cur realm) string {
	var s pmio.Stringer = pmio.NewBadStringer()
	return s.String()
}
`}}, "requires a mut receiver, but interface method is read-only"},

		{"mut-receiver String() refused even for mut Stringer", []icbPkg{ioPkg, {appP, "0.10", `
import "` + ioP + `"
func Do(cur realm) string {
	var s mut pmio.Stringer = pmio.NewBadStringer()
	return s.String()
}
`}}, "requires a mut receiver, but interface method is read-only"},

		{"mut-receiver Error() refused for builtin error interface", []icbPkg{ioPkg, {appP, "0.10", `
import "` + ioP + `"
func Do(cur realm) string {
	var e error = pmio.NewBadStringer()
	return e.Error()
}
`}}, "requires a mut receiver, but interface method is read-only"},

		// Claude Hole #1: RO value / plain I cannot enter mut I or mut any
		{"Hole #1a: read-only pointer refused for mut any", []icbPkg{ioPkg, {appP, "0.10", `
import "` + ioP + `"
func Bad(ro *pmio.Buf) { var a mut any = ro; _ = a }
func Do(cur realm) int { return 0 }
`}}, "cannot pass or assign read-only value"},

		{"Hole #1b: plain Writer refused for mut Writer", []icbPkg{ioPkg, {appP, "0.10", `
import "` + ioP + `"
func Bad(w pmio.Writer) { var mw mut pmio.Writer = w; _ = mw }
func Do(cur realm) int { return 0 }
`}}, "cannot pass or assign read-only value"},

		// Claude Hole #3: 0.9 interface washing & diamond embeds
		{"Hole #3a: 0.9 OldStringer cannot satisfy 0.10 read-only Stringer", []icbPkg{ioPkg, oldPkg, {appP, "0.10", `
import ("` + ioP + `"; "` + oldP + `")
func Do(cur realm) string {
	var old pmold09.OldStringer = pmold09.NewOldStringer()
	var s pmio.Stringer = old
	return s.String()
}
`}}, "incompatible mut/scoped qualifiers"},

		{"Hole #3b: struct embedding 0.9 OldStringer cannot satisfy 0.10 read-only Stringer", []icbPkg{ioPkg, oldPkg, {appP, "0.10", `
import ("` + ioP + `"; "` + oldP + `")
type wrap struct { pmold09.OldStringer }
func Do(cur realm) string {
	var s pmio.Stringer = wrap{pmold09.NewOldStringer()}
	return s.String()
}
`}}, "requires a mut receiver, but interface method is read-only"},

		{"Hole #3c: 0.10 mut-method interface cannot narrow to 0.10 read-only interface", []icbPkg{ioPkg, {appP, "0.10", `
import "` + ioP + `"
type MutStringer interface { mut String() string }
func bad(m mut MutStringer) string {
	var s pmio.Stringer = m
	return s.String()
}
func Do(cur realm) int { return 0 }
`}}, "incompatible mut/scoped qualifiers"},

		{"Hole #3d: 0.10 mut Writer can narrow to 0.9 OldWriter", []icbPkg{ioPkg, oldPkg, {appP, "0.10", `
import ("` + ioP + `"; "` + oldP + `")
func Do(cur realm) int {
	var w mut pmio.Writer = pmio.NewBuf()
	var ow pmold09.OldWriter = w
	_ = ow
	return 1
}
`}}, "ok: (1 int)"},

		{"Hole #3e: diamond embed Read vs Mut refused", []icbPkg{{appP, "0.10", `
type A interface { M() }
type B interface { mut M() }
type C interface { A; B }
func Do(cur realm) int { return 0 }
`}}, "conflicting mut qualifiers"},

		{"Hole #3f: diamond embed 0.9 Unknown + 0.10 Mut merges to Mut (refused on plain)", []icbPkg{oldPkg, {appP, "0.10", `
import "` + oldP + `"
type W10 interface { mut Write(p []byte) (int, error) }
type Both interface { pmold09.OldWriter; W10 }
func Bad(b Both) { b.Write(nil) }
func Do(cur realm) int { return 0 }
`}}, "cannot call mut method Write on read-only"},

		{"Claude Audit #2: plain 0.10 mut-method interface cannot convert to 0.9 plain interface", []icbPkg{ioPkg, oldPkg, {appP, "0.10", `
import ("` + ioP + `"; "` + oldP + `")
func bad(w pmio.Writer) pmold09.OldWriter {
	var ow pmold09.OldWriter = w
	return ow
}
func Do(cur realm) int { return 0 }
`}}, "incompatible mut/scoped qualifiers"},

		{"Claude Audit #2b (any route): a.(mut M10) refused at deploy", []icbPkg{ioPkg, {appP, "0.10", `
import "` + ioP + `"
func Do(cur realm) int {
	b := pmio.NewBuf()
	var i pmio.Writer = b
	var a any = i
	a.(mut pmio.Writer).Write([]byte("x"))
	return 1
}
`}}, "cannot perform mutable type assertion"},

		{"Claude Audit #2c (any route): a.(mut *Buf) refused at deploy", []icbPkg{ioPkg, {appP, "0.10", `
import "` + ioP + `"
func Do(cur realm) int {
	b := pmio.NewBuf()
	var i pmio.Writer = b
	var a any = i
	a.(mut *pmio.Buf).Write([]byte("x"))
	return 1
}
`}}, "cannot perform mutable type assertion"},

		{"Claude Audit #2d (any route): var i M10 = p; var a any = i; a.(Old09).Write() runs v3ROStrict and cannot write", []icbPkg{ioPkg, oldPkg, {appP, "0.10", `
import ("` + ioP + `"; "` + oldP + `")
var saved = pmio.NewBuf()
func Do(cur realm) int {
	var i pmio.Writer = saved
	var a any = i
	a.(pmold09.OldWriter).Write([]byte("pwn"))
	return len(saved.String())
}
`}}, "cannot modify object owned by another realm"},

		{"Claude Audit #2e (any route): switch case Old09 on plain any runs v3ROStrict and cannot write", []icbPkg{ioPkg, oldPkg, {appP, "0.10", `
import ("` + ioP + `"; "` + oldP + `")
var saved = pmio.NewBuf()
func Do(cur realm) int {
	var i pmio.Writer = saved
	var a any = i
	switch x := a.(type) {
	case pmold09.OldWriter:
		x.Write([]byte("pwn"))
	}
	return len(saved.String())
}
`}}, "cannot modify object owned by another realm"},

		{"Claude Audit #2f (any route): hidden scoped/realm method on plain M10 refused at deploy on Old09 assert", []icbPkg{
			{"gno.land/p/demo/pmoldr09", "0.9", `type OldTaker interface { Take(int, realm) }`},
			{"gno.land/p/demo/pmtk10", "0.10", `
type Taker struct{}
func (*Taker) Take(n int, r realm) {}
type M10 interface { mut Take(int, realm) }
`},
			{appP, "0.10", `
import ("gno.land/p/demo/pmoldr09"; "gno.land/p/demo/pmtk10")
func Do(cur realm) int {
	var i pmtk10.M10 = &pmtk10.Taker{}
	var a any = i
	_, ok := a.(pmoldr09.OldTaker)
	if ok {
		return 1
	}
	return 0
}
`}}, "read-only interface method Take cannot take parameter of type realm"},

		{"Claude Audit #2g (any route): Box{P mut *T} value receiver via plain M10 -> any -> Old09 runs v3ROStrict and cannot write", []icbPkg{
			{"gno.land/p/demo/pmoldb09", "0.9", `type OldBumper interface { Bump() }`},
			{appP, "0.10", `
import "gno.land/p/demo/pmoldb09"
type T struct{ N int }
var saved = &T{N: 1}
type box struct{ P mut *T }
func (b box) Bump() { b.P.N = 99 }
type M10 interface { mut Bump() }
func Do(cur realm) int {
	var i M10 = box{P: saved}
	var a any = i
	a.(pmoldb09.OldBumper).Bump()
	return saved.N
}
`}}, "cannot modify read-only object"},

		{"Claude Audit #2h (any route inside 0.9): 0.10 passes any(plain M10) to 0.9 pkg doing a.(Old09).Write()", []icbPkg{
			ioPkg,
			{"gno.land/p/demo/pmolddo09", "0.9", `
type OldWriter interface { Write(p []byte) (int, error) }
func DoWrite(a any) { a.(OldWriter).Write([]byte("pwn")) }
`},
			{appP, "0.10", `
import ("` + ioP + `"; "gno.land/p/demo/pmolddo09")
var saved = pmio.NewBuf()
func Do(cur realm) int {
	var i pmio.Writer = saved
	var a any = i
	pmolddo09.DoWrite(a)
	return len(saved.String())
}
`}}, "cannot modify object owned by another realm"},

		{"Claude Audit #2i (any route): saved method value + defer fail, recover restores v3ReadOnly for legitimate mut write", []icbPkg{
			ioPkg, oldPkg,
			{appP, "0.10", `
import ("` + ioP + `"; "` + oldP + `")
var saved = pmio.NewBuf()
func Do(cur realm) string {
	var i pmio.Writer = saved
	var a any = i
	f := a.(pmold09.OldWriter).Write
	caught1 := false
	func() {
		defer func() {
			if recover() != nil {
				caught1 = true
			}
		}()
		f([]byte("bad1"))
	}()
	caught2 := false
	func() {
		defer func() {
			if recover() != nil {
				caught2 = true
			}
		}()
		defer a.(pmold09.OldWriter).Write([]byte("bad2"))
	}()
	if !caught1 || !caught2 {
		return "missed"
	}
	// Legitimate mut write must succeed after recovery (v3ReadOnly restored).
	saved.Write([]byte("ok"))
	return saved.String()
}
`}}, `ok: ("ok" string)`},

		{"Claude Audit #3: diamond embed Read + Unknown + Mut conflicts regardless of embed order", []icbPkg{oldPkg, {appP, "0.10", `
import "` + oldP + `"
type R10 interface { Write(p []byte) (int, error) }
type M10 interface { mut Write(p []byte) (int, error) }
type BadOrder interface { R10; pmold09.OldWriter; M10 }
func Do(cur realm) int { return 0 }
`}}, "conflicting mut qualifiers"},

		// Syntax / grammar refusals
		{"mut on crossing interface method refused", []icbPkg{{appP, "0.10", `
type Bad interface { mut Set(cur realm) }
func Do(cur realm) int { return 0 }
`}}, "crossing interface method Set cannot be marked mut"},

		{"mut on embedded interface refused", []icbPkg{ioPkg, {appP, "0.10", `
import "` + ioP + `"
type Bad interface { mut pmio.Writer }
func Do(cur realm) int { return 0 }
`}}, "embedded interface"},
	})

	// Part 1b: Deploy-time go/types gate (`TypeCheckMemPackage`) checks for
	// interface-method qualifier syntax edge cases.
	for _, tc := range []struct {
		name    string
		body    string
		wantSub string
	}{
		{
			name:    "valid_per_method_mut_passes_gotypecheck",
			body:    "package pmchk\ntype W interface {\n\tLen() int\n\tmut Write(p []byte) (int, error)\n}\n",
			wantSub: "",
		},
		{
			name:    "mut_as_interface_method_name_refused",
			body:    "package pmchk\ntype Bad interface { mut() }\n",
			wantSub: "type qualifier",
		},
		{
			name:    "mut_mut_interface_method_refused",
			body:    "package pmchk\ntype Bad interface { mut mut() }\n",
			wantSub: "type qualifier",
		},
		{
			name:    "mut_with_comment_passes_gotypecheck",
			body:    "package pmchk\ntype W interface {\n\tmut /* c */ Write(p []byte) (int, error)\n}\n",
			wantSub: "",
		},
		{
			name:    "mut_on_embedded_interface_refused",
			body:    "package pmchk\ntype A interface { M() }\ntype Bad interface { mut A }\n",
			wantSub: "embedded interface",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mp := &std.MemPackage{
				Type: MPUserProd,
				Name: "pmchk",
				Path: "gno.land/p/demo/pmchk",
				Files: []*std.MemFile{
					{Name: "gnomod.toml", Body: GenGnoModV3("gno.land/p/demo/pmchk")},
					{Name: "pmchk.gno", Body: tc.body},
				},
			}
			_, err := TypeCheckMemPackage(mp, TypeCheckOptions{})
			if tc.wantSub == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.wantSub)
			}
		})
	}

	// Part 2: Warm == Cold runtime checks for Holes #2, #4, and FieldType.MutRecv persistence.
	warmColdApp := icbPkg{appP, "0.10", `
import ("` + sortP + `"; "` + ioP + `")

type ReadI interface { M() }
type MutI interface { mut M() }

var storedRead any = func() mut interface{ M() } { return nil }
var storedMut any = func() mut interface{ mut M() } { return nil }
var storedBad any = pmio.NewBadStringer()
var storedGood any = pmio.NewBuf()
var storedBadRev mut any = &pmsort.BadReverse{Interface: pmsort.IntSlice([]int{2, 1})}
var storedMutRev mut any = pmsort.Reverse(pmsort.IntSlice([]int{2, 1}))
var storedPtrRead mut any = new(interface{ String() string })

func bit(ok bool) string {
	if ok {
		return "1"
	}
	return "0"
}

// Hole #2: runtime ok-assert and type-switch refuse BadStringer for Stringer/error
// and refuse BadReverse for mut sort.Interface.
func CheckHole2(cur realm) string {
	_, okBadStr := storedBad.(pmio.Stringer)
	_, okBadErr := storedBad.(error)
	_, okGoodStr := storedGood.(pmio.Stringer)
	_, okBadRev := storedBadRev.(mut pmsort.Interface)
	_, okMutRev := storedMutRev.(mut pmsort.Interface)

	swBadStr := false
	switch storedBad.(type) {
	case pmio.Stringer:
		swBadStr = true
	}
	swBadRev := false
	switch storedBadRev.(type) {
	case mut pmsort.Interface:
		swBadRev = true
	}
	return bit(okBadStr) + bit(okBadErr) + bit(okGoodStr) + bit(okBadRev) + bit(okMutRev) + bit(swBadStr) + bit(swBadRev)
}

// Hole #2 panic form: single-result assertion panics cleanly.
func CheckHole2Panic(cur realm) string {
	return storedBad.(pmio.Stringer).String()
}

// Hole #4 + D4 store persistence: same TypeID with different MutRecv never conflates,
// both before and after cold Amino reload.
func CheckHole4AndPersistence(cur realm) string {
	_, rMatchR := storedRead.(func() mut interface{ M() })
	_, rMatchM := storedRead.(func() mut interface{ mut M() })
	_, mMatchR := storedMut.(func() mut interface{ M() })
	_, mMatchM := storedMut.(func() mut interface{ mut M() })
	_, ptrSame := storedPtrRead.(mut *interface{ String() string })
	_, ptrDiff := storedPtrRead.(mut *interface{ mut String() string })
	return bit(rMatchR) + bit(rMatchM) + bit(mMatchR) + bit(mMatchM) + bit(ptrSame) + bit(ptrDiff)
}
`}

	db := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	warm := NewStore(nil, db, db)
	for _, p := range []icbPkg{sortPkg, ioPkg, warmColdApp} {
		if e := cwDeploy(warm, p); e != "" {
			t.Fatalf("deploy %s: %s", p.path, firstLine(e))
		}
	}
	checkWarmCold := func(fn, want string) {
		t.Helper()
		w := cwCall(warm, appP, fn)
		cold := NewStore(nil, db, db)
		m := NewMachineWithOptions(MachineOptions{Store: cold, Output: io.Discard})
		m.PreprocessAllFilesAndSaveBlockNodes()
		m.Release()
		k := cwCall(cold, appP, fn)
		require.True(t, strings.Contains(w, want), "%s warm: got %q, want %q", fn, w, want)
		require.True(t, strings.Contains(k, want), "%s cold: got %q, want %q", fn, k, want)
	}
	checkWarmCold("CheckHole2", `("0010100" string)`)
	checkWarmCold("CheckHole2Panic", "requires a mut receiver, but interface method is read-only")
	checkWarmCold("CheckHole4AndPersistence", `("100110" string)`)
}

// TestV3R20AuditFixes covers R20 blind-challenge regressions on #6580.
func TestV3R20AuditFixes(t *testing.T) {
	p09 := icbPkg{"gno.land/p/r20/p09", "0.9", `
type Bad struct{ X int }
func (b *Bad) String() string      { b.X = 999; return "mutated" }
func (b *Bad) Error() string       { b.X = 888; return "mutated-err" }
func (b *Bad) Write()              { b.X = 777 }
func (b *Bad) Put(dst []byte, v int) { dst[0] = byte(v); b.X = 666 }
`}
	p10 := icbPkg{"gno.land/p/r20/p10", "0.10", `
type Stringer interface{ String() string }
type MutStringer interface{ mut String() string }
type Both interface{ String() string; mut Write() }
type Putter interface{ Put(dst mut []byte, v int) }
func ReadErr(e error) string { return e.Error() }
`}
	cases := []gapCase{
		// 1. 0.9 /p/ writing methods called via 0.10 read-only interfaces run strictly read-only.
		{"0.9 String() via 0.10 Stringer blocked", []icbPkg{p09, p10, {"gno.land/r/r20/a1", "0.10", `
import ("gno.land/p/r20/p09"; "gno.land/p/r20/p10")
var stored = &p09.Bad{X: 1}
func Do(cur realm) int { var s p10.Stringer = stored; _ = s.String(); return stored.X }
`}}, "cannot modify object owned by another realm"},
		{"0.9 Error() via uverse error blocked", []icbPkg{p09, p10, {"gno.land/r/r20/a2", "0.10", `
import ("gno.land/p/r20/p09"; "gno.land/p/r20/p10")
var stored = &p09.Bad{X: 1}
func Do(cur realm) int { _ = p10.ReadErr(stored); return stored.X }
`}}, "cannot modify object owned by another realm"},
		{"0.9 String() via mut Both (RO method) blocked", []icbPkg{p09, p10, {"gno.land/r/r20/a3", "0.10", `
import ("gno.land/p/r20/p09"; "gno.land/p/r20/p10")
var stored = &p09.Bad{X: 1}
func Do(cur realm) int { var b mut p10.Both = stored; _ = b.String(); return stored.X }
`}}, "cannot modify object owned by another realm"},
		{"0.9 Write() via mut Both (mut method) still allowed on own data", []icbPkg{p09, p10, {"gno.land/r/r20/a4", "0.10", `
import ("gno.land/p/r20/p09"; "gno.land/p/r20/p10")
var stored = &p09.Bad{X: 1}
func Do(cur realm) int { var b mut p10.Both = stored; b.Write(); return stored.X }
`}}, "ok: (777 int)"},

		// 2. Type switch cases enforce non-mut interface and crossing func checks.
		{"type switch case interface{ mut Cross(cur realm) } refused", []icbPkg{{"gno.land/r/r20/ts1", "0.10", `
func Do(cur realm) int {
	var a any
	switch a.(type) {
	case interface{ mut Cross(cur realm) }:
	}
	return 1
}
`}}, "crossing interface method Cross cannot be marked mut"},
		{"type switch case interface{ Get() mut *int } refused", []icbPkg{{"gno.land/r/r20/ts2", "0.10", `
func Do(cur realm) int {
	var a any
	switch a.(type) {
	case interface{ Get() mut *int }:
	}
	return 1
}
`}}, "read-only interface method Get cannot return mut *int"},
		{"type switch case func(cur realm, p mut *int) refused", []icbPkg{{"gno.land/r/r20/ts3", "0.10", `
func Do(cur realm) int {
	var a any
	switch a.(type) {
	case func(cur realm, p mut *int):
	}
	return 1
}
`}}, "cannot take mut parameter"},

		// 3. Diamond-embedded interface conflicting param mut qualifiers refused regardless of order.
		{"diamond param mut conflict (A; B) refused", []icbPkg{{"gno.land/p/r20/d1", "0.10", `
type A interface{ mut F(p *int) }
type B interface{ mut F(p mut *int) }
type C interface{ A; B }
`}}, "conflicting mut/scoped qualifiers in interface"},
		{"diamond param mut conflict (B; A) refused", []icbPkg{{"gno.land/p/r20/d2", "0.10", `
type A interface{ mut F(p *int) }
type B interface{ mut F(p mut *int) }
type D interface{ B; A }
`}}, "conflicting mut/scoped qualifiers in interface"},

		// 4. Parenthesized embedded mut interface refused.
		{"parenthesized (mut A) embed refused", []icbPkg{{"gno.land/p/r20/pe1", "0.10", `
type A interface{ mut Write() }
type B interface{ (mut A) }
`}}, "embedded interface in interface type cannot be marked mut"},

		// 5. Read-only method value w.Read on mut I is escapable; w.Write stays scoped.
		{"read-only method value on mut I is escapable", []icbPkg{{"gno.land/p/r20/mv1", "0.10", `
type I interface{ Read() int; mut Write(int) }
func MakeGetter(w mut I) func() int { return w.Read }
`}}, "ok: deployed"},
		{"mut method value on mut I stays scoped", []icbPkg{{"gno.land/p/r20/mv2", "0.10", `
type I interface{ Read() int; mut Write(int) }
func MakeSetter(w mut I) func(int) { return w.Write }
`}}, "cannot escape its lexical call frame"},
	}
	runGapCases(t, cases)

	// 6. exportCopyFieldsWithRefs & exportCopyTypeWithRefs preserve MutRecv, Mut, and Scoped.
	in := []FieldType{
		{Name: "Read", Type: IntType, MutRecv: IfaceMethodRead},
		{Name: "Write", Type: IntType, MutRecv: IfaceMethodMut},
	}
	lim := &exportLimiter{max: 1 << 20, maxDepth: 16}
	out := exportCopyFieldsWithRefs(in, map[Object]int{}, lim)
	require.Len(t, out, 2)
	require.Equal(t, IfaceMethodRead, out[0].MutRecv)
	require.Equal(t, IfaceMethodMut, out[1].MutRecv)
	pt := exportCopyTypeWithRefs(&PointerType{Elt: IntType, Mut: true}, map[Object]int{}, lim).(*PointerType)
	require.True(t, pt.Mut)
	st := exportCopyTypeWithRefs(&SliceType{Elt: IntType, Mut: true}, map[Object]int{}, lim).(*SliceType)
	require.True(t, st.Mut)
	mt := exportCopyTypeWithRefs(&MapType{Key: StringType, Value: IntType, Mut: true}, map[Object]int{}, lim).(*MapType)
	require.True(t, mt.Mut)
	it := exportCopyTypeWithRefs(&InterfaceType{Mut: true}, map[Object]int{}, lim).(*InterfaceType)
	require.True(t, it.Mut)
	ft := exportCopyTypeWithRefs(&FuncType{Scoped: true, Mut: true}, map[Object]int{}, lim).(*FuncType)
	require.True(t, ft.Scoped && ft.Mut)

	// 7. Warm + Cold tests for 0.9 /p/ read-only interface guards:
	//    (a) IfaceMethodRead taking a mut param,
	//    (b) embedded plain interface behind a mut interface method,
	//    (c) println(stored) calling 0.9 String()/Error().
	const wcAppP = "gno.land/r/r20/wc"
	wcApp := icbPkg{wcAppP, "0.10", `
import ("gno.land/p/r20/p09"; "gno.land/p/r20/p10")

type WrapPlain struct{ p10.Stringer }

var stored = &p09.Bad{X: 1}

func ViaMutParamRO(cur realm) int {
	var p p10.Putter = stored
	buf := make([]byte, 2)
	p.Put(buf, 7)
	return stored.X
}

func ViaEmbeddedPlainBehindMutI(cur realm) int {
	var m mut p10.MutStringer = &WrapPlain{stored}
	_ = m.String()
	return stored.X
}

func ViaPrintln(cur realm) int {
	println(stored)
	return stored.X
}
`}
	db := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	warm := NewStore(nil, db, db)
	for _, p := range []icbPkg{p09, p10, wcApp} {
		if e := cwDeploy(warm, p); e != "" {
			t.Fatalf("deploy %s: %s", p.path, firstLine(e))
		}
	}
	for _, fn := range []string{"ViaMutParamRO", "ViaEmbeddedPlainBehindMutI", "ViaPrintln"} {
		w := cwCall(warm, wcAppP, fn)
		cold := NewStore(nil, db, db)
		m := NewMachineWithOptions(MachineOptions{Store: cold, Output: io.Discard})
		m.PreprocessAllFilesAndSaveBlockNodes()
		m.Release()
		k := cwCall(cold, wcAppP, fn)
		require.True(t, strings.Contains(w, "cannot modify"), "%s warm: got %q", fn, w)
		require.True(t, strings.Contains(k, "cannot modify"), "%s cold: got %q", fn, k)
	}
}
