package gnolang

import (
	"strings"
	"testing"
)

// TestInterrealmV3StdlibInterfaceErgo verifies the five stdlib-driven 0.10
// checker/runtime rules discovered while migrating io and bytes (all warm == cold):
//  1. Mutable type assertions and type switches (`v.(mut T)`, `case mut T:`) work
//     on any `mut I` interface, not only `mut any`, while rejecting plain `I`.
//  2. Non-reference value types (stateless structs, structs holding `mut` fields,
//     primitives) satisfy `mut I` / `mut any`, while RO-projected structs and
//     non-mut embedded pointers stay rejected.
//  3. Stdlib globals explicitly typed `mut` (e.g., io.Discard) retain `mut` when
//     read (never `/p/` or `/r/`), and `checkMutAssertOwner` permits primitives
//     and zero-field fresh/stdlib structs (never foreign realm objects).
//  4. Copying from a read-only slice of `mut` elements gives an actionable hint.
//  5. Assigning a read-only `*T` to `mut I` reports a read-only value error, not
//     a misleading embedded-pointer error.
func TestInterrealmV3StdlibInterfaceErgo(t *testing.T) {
	const (
		stdP  = "myiostd" // IsStdlib("myiostd") == true (no slash / no dot)
		libP  = "gno.land/p/demo/iob"
		vicP  = "gno.land/r/demo/vic"
		evilP = "gno.land/r/demo/evil"
	)
	stdLib := icbPkg{stdP, "0.10", `
type Writer interface { mut Write(p []byte) int }
type StringWriter interface { mut WriteString(s string) int }
type Reader interface { mut Read(p mut []byte) int }
type ReadCloser interface { Reader; mut Close() error }
type ReaderFrom interface { mut ReadFrom(r mut Reader) int }

type discard struct{}
func (discard) Write(p []byte) int { return len(p) }
func (discard) WriteString(s string) int { return len(s) + 100 }
func (discard) ReadFrom(r mut Reader) int {
	b := make([]byte, 4)
	return r.Read(b) + 1000
}

var Discard mut Writer = discard{}
var PlainDiscard Writer = discard{}
var MutSlice mut []byte = []byte{1, 2}

type stdoutWriter struct{}
func (*stdoutWriter) Write(p []byte) int { return len(p) }
func (*stdoutWriter) WriteString(s string) int { return len(s) + 200 }
var Stdout mut Writer = &stdoutWriter{}

type Buf struct { N int }
func (b mut *Buf) Write(p []byte) int { b.N += len(p); return len(p) }
func (b mut *Buf) WriteString(s string) int { b.N += len(s) + 10; return len(s) }
func (b mut *Buf) Read(p mut []byte) int { p[0] = byte(b.N); return 1 }
var ROBuf = &Buf{N: 7} // declared without mut: stays read-only to callers

func WriteString(w mut Writer, s string) int {
	if sw, ok := w.(mut StringWriter); ok {
		return sw.WriteString(s)
	}
	return w.Write([]byte(s))
}

func WriteSwitch(w mut Writer, s string) int {
	switch x := w.(type) {
	case mut StringWriter:
		return x.WriteString(s)
	default:
		return w.Write([]byte(s))
	}
}

type nopCloser struct { mut Reader }
func (nopCloser) Close() error { return nil }
func NopCloser(r mut Reader) mut ReadCloser { return nopCloser{r} }

type multiReader struct { rs mut []mut Reader }
func (mr mut *multiReader) Read(p mut []byte) int {
	if len(mr.rs) == 1 {
		if inner, ok := mr.rs[0].(mut *multiReader); ok {
			mr.rs = inner.rs
		}
	}
	return mr.rs[0].Read(p)
}
func MultiReader(rs mut ...mut Reader) mut Reader {
	c := make([]mut Reader, len(rs))
	copy(c, rs)
	return &multiReader{c}
}
`}
	userLib := icbPkg{libP, "0.10", `
import "` + stdP + `"
type PDiscard struct{}
func (PDiscard) Write(p []byte) int { return len(p) }
var GlobalWriter mut myiostd.Writer = PDiscard{}
type EmbRO struct { *myiostd.Buf }
type Box struct { P mut *int }
type ROWrap struct { P *int }
func NewBox(v int) mut *Box { return &Box{P: &v} }
`}

	cases := []struct {
		name string
		pkgs []icbPkg
		want string
	}{
		// --- #1: mut assert & mut type switch on non-empty mut I ---
		{"mut interface assert on mut Writer uses StringWriter fast path", []icbPkg{stdLib, {vicP, "0.10", `
import "` + stdP + `"
func Do(cur realm) int {
	b := &myiostd.Buf{}
	_ = myiostd.WriteString(b, "hi")
	return b.N
}
`}}, "ok: (12 int)"},
		{"mut type switch on mut Writer uses StringWriter fast path", []icbPkg{stdLib, {vicP, "0.10", `
import "` + stdP + `"
func Do(cur realm) int {
	b := &myiostd.Buf{}
	_ = myiostd.WriteSwitch(b, "hi")
	return b.N
}
`}}, "ok: (12 int)"},
		{"mut concrete assert on mut Reader flattens nested multiReader", []icbPkg{stdLib, {vicP, "0.10", `
import "` + stdP + `"
func Do(cur realm) int {
	r := myiostd.MultiReader(myiostd.MultiReader(&myiostd.Buf{N: 42}))
	p := make([]byte, 1)
	_ = r.Read(p)
	return int(p[0])
}
`}}, "ok: (42 int)"},
		{"mut interface assert on plain non-mut Writer refused at deploy", []icbPkg{stdLib, {vicP, "0.10", `
import "` + stdP + `"
func Bad(w myiostd.Writer) { _, _ = w.(mut myiostd.StringWriter) }
`}}, "requires mut myiostd.Writer"},
		{"mut type switch on plain non-mut Writer refused at deploy", []icbPkg{stdLib, {vicP, "0.10", `
import "` + stdP + `"
func Bad(w myiostd.Writer) { switch w.(type) { case mut myiostd.StringWriter: } }
`}}, "requires mut myiostd.Writer"},
		{"mut interface assert on mut Writer inside RO function refused at deploy", []icbPkg{stdLib, {vicP, "0.10", `
import "` + stdP + `"
func Render() { var w mut myiostd.Writer = &myiostd.Buf{}; _, _ = w.(mut myiostd.StringWriter) }
`}}, "cannot perform mutable type assertion"},

		// --- #2: value types satisfying mut I / mut any ---
		{"nopCloser value struct embedding mut Reader satisfies mut ReadCloser", []icbPkg{stdLib, {vicP, "0.10", `
import "` + stdP + `"
func Do(cur realm) int {
	rc := myiostd.NopCloser(&myiostd.Buf{N: 9})
	p := make([]byte, 1)
	_ = rc.Read(p)
	return int(p[0])
}
`}}, "ok: (9 int)"},
		{"primitive value in mut any passes both RW and RO assertions", []icbPkg{stdLib, {vicP, "0.10", `
func Render() int {
	var a mut any = 42
	return a.(int)
}
func Do(cur realm) int {
	var a mut any = 7
	return a.(int) + Render()
}
`}}, "ok: (49 int)"},
		{"RO-projected struct with mut field refused for mut any", []icbPkg{stdLib, userLib, {vicP, "0.10", `
import "` + libP + `"
func Bad(ro *iob.Box) {
	cp := *ro
	var a mut any = cp
	_ = a
}
`}}, "cannot pass or assign read-only value"},
		{"struct embedding non-mut pointer refused for mut Writer", []icbPkg{stdLib, userLib, {vicP, "0.10", `
import "` + stdP + `"
import "` + libP + `"
func Bad() {
	var w mut myiostd.Writer = iob.EmbRO{Buf: &myiostd.Buf{}}
	_ = w
}
`}}, "promoted mut receiver traverses a non-mut embedded pointer"},
		{"struct holding RO pointer through mut any stays read-only", []icbPkg{stdLib, userLib, {vicP, "0.10", `
import "` + libP + `"
func Bad(p *int) {
	var a mut any = iob.ROWrap{P: p}
	w := a.(iob.ROWrap)
	*w.P = 1
}
`}}, "cannot mutate read-only reference"},

		// --- #3: stdlib mut globals & zero-field checkMutAssertOwner ---
		{"stdlib mut Discard works with WriteString fast path and direct mut ReaderFrom assert", []icbPkg{stdLib, {vicP, "0.10", `
import "` + stdP + `"
func Do(cur realm) int {
	a := myiostd.WriteString(myiostd.Discard, "abc")
	rf := myiostd.Discard.(mut myiostd.ReaderFrom)
	b := rf.ReadFrom(&myiostd.Buf{N: 5})
	return a + b
}
`}}, "ok: (1104 int)"},
		{"stdlib mut Discard works inside read-only Render", []icbPkg{stdLib, {vicP, "0.10", `
import "` + stdP + `"
func Render() int {
	return myiostd.WriteString(myiostd.Discard, "ab")
}
func Do(cur realm) int { return Render() }
`}}, "ok: (102 int)"},
		{"reassigning stdlib mut global still refused", []icbPkg{stdLib, {vicP, "0.10", `
import "` + stdP + `"
func Do(cur realm) int { myiostd.Discard = &myiostd.Buf{}; return 0 }
`}}, "cannot directly mutate myiostd.Discard"},
		{"non-mut stdlib global stays read-only to callers", []icbPkg{stdLib, {vicP, "0.10", `
import "` + stdP + `"
func Do(cur realm) int { myiostd.ROBuf.N = 1; return 0 }
`}}, "cannot mutate read-only reference"},
		{"/p/ library mut global still projects to read-only to callers", []icbPkg{stdLib, userLib, {vicP, "0.10", `
import "` + stdP + `"
import "` + libP + `"
func Do(cur realm) int { return myiostd.WriteString(iob.GlobalWriter, "hi") }
`}}, "cannot pass or assign read-only value"},
		{"foreign realm empty struct still rejected by checkMutAssertOwner", []icbPkg{stdLib,
			{"gno.land/p/demo/bag", "0.10", `
type Bag struct { V mut any }
func New() mut *Bag { return &Bag{} }
func (b mut *Bag) Put(v mut any) { b.V = v }
func (b mut *Bag) Get() mut any { return b.V }
`},
			{vicP, "0.10", `
type Empty struct{}
var E = &Empty{}
func Get() any { return E }
`},
			{"gno.land/p/demo/wrap09", "0.9", `
import "gno.land/p/demo/bag"
func Put(b *bag.Bag, v any) { b.Put(v) }
`},
			{evilP, "0.10", `
import "gno.land/p/demo/bag"
import "gno.land/p/demo/wrap09"
import "` + vicP + `"
func Do(cur realm) int {
	b := bag.New()
	wrap09.Put(b, vic.Get())
	_ = b.Get().(mut *vic.Empty)
	return 0
}
`}}, "object is owned by another realm"},

		// --- #4: actionable hint when copying from non-mut slice of mut elements ---
		{"copy from non-mut variadic of mut elements gives actionable hint", []icbPkg{stdLib, {vicP, "0.10", `
import "` + stdP + `"
func bad(rs ...mut myiostd.Reader) {
	c := make([]mut myiostd.Reader, len(rs))
	copy(c, rs)
}
`}}, "mark the slice or variadic parameter mut"},

		// --- #5: clean read-only diagnostic for *T -> mut I ---
		{"read-only pointer to mut interface reports read-only value not embedded pointer", []icbPkg{stdLib, {vicP, "0.10", `
import "` + stdP + `"
func Bad(b *myiostd.Buf) { var w mut myiostd.Writer = b; _ = w }
`}}, "cannot pass or assign read-only value"},

		// --- Adversarial regression tests (Claude blind audit F1, F3, F4, F5, F6, F7) ---
		{"F1a: RO-projected unnamed struct with embedded mut pointer cannot enter mut any", []icbPkg{{"gno.land/p/demo/f1a", "0.10", `
type T struct{ N int }
func (t mut *T) Set(n int) { t.N = n }
type Setter interface{ mut Set(n int) }
type Outer struct{ In struct{ mut *T } }
func Peek(o *Outer) {
	v := o.In
	var a mut any = v
	a.(mut Setter).Set(666)
}
`}}, "cannot pass or assign read-only value"},
		{"F1b: covariant unnamed struct param with non-mut pointer cannot enter mut any", []icbPkg{{"gno.land/p/demo/f1b", "0.10", `
type T struct{ N int }
func (t mut *T) Set(n int) { t.N = n }
type Setter interface{ mut Set(n int) }
func Peek(v struct{ *T }) {
	var a mut any = v
	a.(mut Setter).Set(666)
}
`}}, "cannot pass or assign read-only value"},
		{"F1c: RO-projected unnamed array with mut pointer cannot enter mut any", []icbPkg{{vicP, "0.10", `
type Outer struct{ Arr [1]mut *int }
func Peek(o *Outer) {
	v := o.Arr
	var a mut any = v
	_ = a
}
`}}, "cannot pass or assign read-only value"},
		{"F1d: RO-projected unnamed struct with mut any cannot enter mut any", []icbPkg{{vicP, "0.10", `
type Outer struct{ A struct{ a mut any } }
func Peek(o *Outer) {
	v := o.A
	var a mut any = v
	_ = a
}
`}}, "cannot pass or assign read-only value"},
		{"F1e: fresh unnamed struct with mut pointer or primitives may enter mut any", []icbPkg{
			{"gno.land/p/demo/f1e", "0.10", `
type T struct{ N int }
func (t mut *T) Set(n int) { t.N = n }
type Setter interface{ mut Set(n int) }
`},
			{vicP, "0.10", `
import "gno.land/p/demo/f1e"
func Do(cur realm) int {
	t := &f1e.T{N: 1}
	var a mut any = struct{ mut *f1e.T }{t}
	a.(mut f1e.Setter).Set(42)
	var b mut any = struct{ N int }{10}
	var c mut any = struct{}{}
	_, _ = b, c
	return t.N
}
`}}, "ok: (42 int)"},
		{"F3: stdlib non-interface mut slice global projects read-only to callers", []icbPkg{stdLib, {vicP, "0.10", `
import "` + stdP + `"
func Do(cur realm) int {
	b := myiostd.MutSlice
	b[0] = 9
	return int(b[0])
}
`}}, "cannot mutate read-only reference"},
		{"F4: struct embedding non-mut 0.9 pointer cannot satisfy mut interface", []icbPkg{
			{"gno.land/p/demo/old09", "0.9", `
type T struct{ N int }
func (t *T) Set(n int) { t.N = n }
`},
			{vicP, "0.10", `
import "gno.land/p/demo/old09"
type Setter interface{ mut Set(n int) }
type W struct{ *old09.T }
func Bad(p *old09.T) {
	var m mut Setter = W{p}
	m.Set(1)
}
`}}, "promoted 0.9 receiver traverses a non-mut embedded pointer"},
		{"F4 positive: struct embedding mut 0.9 pointer satisfies mut interface", []icbPkg{
			{"gno.land/p/demo/old09", "0.9", `
type T struct{ N int }
func (t *T) Set(n int) { t.N = n }
`},
			{vicP, "0.10", `
import "gno.land/p/demo/old09"
type Setter interface{ mut Set(n int) }
type WM struct{ mut *old09.T }
func Do(cur realm) int {
	t := &old09.T{N: 1}
	var m mut Setter = WM{t}
	m.Set(9)
	return t.N
}
`}}, "ok: (9 int)"},
		{"F6: stdlib pointer to zero-field struct (&stdoutWriter{}) works with WriteString", []icbPkg{stdLib, {vicP, "0.10", `
import "` + stdP + `"
func Do(cur realm) int {
	return myiostd.WriteString(myiostd.Stdout, "ab")
}
`}}, "ok: (202 int)"},
		{"F7: named struct with mut Reader field and value-receiver method satisfies mut ReadCloser and mut assert", []icbPkg{stdLib,
			{"gno.land/p/demo/f7", "0.10", `
import "` + stdP + `"
type nopCloser struct { mut myiostd.Reader }
func (nopCloser) Close() error { return nil }
type WriterTo interface { mut WriteTo(w mut myiostd.Writer) int }
func (n nopCloser) WriteTo(w mut myiostd.Writer) int {
	b := make([]byte, 1)
	n.Read(b)
	return w.Write(b) + int(b[0])
}
func New(r mut myiostd.Reader) mut myiostd.ReadCloser { return nopCloser{r} }
`},
			{vicP, "0.10", `
import "` + stdP + `"
import "gno.land/p/demo/f7"
func Do(cur realm) int {
	rc := f7.New(&myiostd.Buf{N: 7})
	wt := rc.(mut f7.WriterTo)
	return wt.WriteTo(&myiostd.Buf{})
}
`}}, "ok: (8 int)"},
		{"scoped func cannot enter mut any", []icbPkg{{"gno.land/p/demo/sc1", "0.10", `
func Bad(cb scoped func()) {
	var a mut any = cb
	_ = a
}
`}}, "scoped value"},

		// --- Round 2 Claude blind audit regression tests (B1, B2, B3, &std.Discard) ---
		{"B1: pointer to interface variable holding empty struct does not bypass v3ReadOnly in checkMutAssertOwner", []icbPkg{
			{"gno.land/p/demo/b1i09", "0.9", `
type Trigger interface { Run() }
`},
			{"gno.land/p/demo/b1lib", "0.10", `
import "gno.land/p/demo/b1i09"
type H struct { A mut any }
func (h mut *H) Put(v mut any) { h.A = v }
func (h *H) Get() any { return h.A }
type Trigger = b1i09.Trigger
type T struct { A mut any }
func (t mut *T) Run() {
	p := t.A.(mut *any)
	*p = 42
}
`},
			{vicP, "0.10", `
import "gno.land/p/demo/b1lib"
type empty struct{}
func Do(cur realm) int {
	var w any = empty{}
	t := &b1lib.T{A: &w}
	var ro b1lib.Trigger = t // plain 0.9 interface: Run executes under m.v3ReadOnly == true
	ro.Run()
	return 0
}
`}}, "cannot assert mut"},
		{"B2: struct embedding non-mut 0.9 pointer with value receiver cannot satisfy mut interface", []icbPkg{
			{"gno.land/p/demo/old09v", "0.9", `
type T struct{ N int }
type Box struct{ P *T }
func (b Box) Set() { b.P.N = 1 }
`},
			{vicP, "0.10", `
import "gno.land/p/demo/old09v"
type Setter interface{ Set() }
type W struct{ *old09v.Box }
func Bad(b *old09v.Box) {
	var m mut Setter = W{b}
	m.Set()
}
`}}, "promoted 0.9 receiver traverses a non-mut embedded pointer"},
		{"B3: mut []*T boxed in mut any cannot be asserted to mut []mut *T", []icbPkg{{vicP, "0.10", `
type T struct{ N int }
var saved = &T{N: 1}
func peek(cur realm, ro *T) int {
	s := []*T{ro}
	var a mut any = s
	q := a.(mut []mut *T)
	q[0].N = 99
	return q[0].N
}
func Do(cur realm) int { return peek(cur, saved) }
`}}, "is not of type"},
		{"taking address of stdlib mut global produces read-only pointer", []icbPkg{stdLib, {vicP, "0.10", `
import "` + stdP + `"
func Do(cur realm) int {
	p := &myiostd.Discard
	*p = &myiostd.Buf{}
	return 0
}
`}}, "cannot mutate read-only reference"},
		{"Probe 1: fresh non-stdlib empty struct from outer frame rejected under v3ReadOnly", []icbPkg{
			{"gno.land/p/demo/p1i09", "0.9", `
type Trigger interface { Run() }
`},
			{"gno.land/p/demo/p1lib", "0.10", `
import "gno.land/p/demo/p1i09"
type Trigger = p1i09.Trigger
type T struct { A mut any }
type Key interface { mut Ping() int }
func (t mut *T) Run() {
	_ = t.A.(mut Key)
}
`},
			{vicP, "0.10", `
import "gno.land/p/demo/p1lib"
type admin struct{}
func (a mut *admin) Ping() int { return 1 }
func Do(cur realm) int {
	k := &admin{} // fresh empty struct allocated before v3ReadOnly stretch
	t := &p1lib.T{A: k}
	var ro p1lib.Trigger = t // plain 0.9 interface enters v3ReadOnly
	ro.Run()
	return 0
}
`}}, "cannot assert mut"},
		{"Probe 2: 0.10 struct with mut field and value receiver embedded via non-mut pointer rejected for mut interface", []icbPkg{
			{"gno.land/p/demo/p2lib", "0.10", `
type T struct{ N int }
type Box struct{ P mut *T }
func (b Box) Set() { b.P.N = 1 }
type Setter interface{ Set() }
type W struct{ *Box }
func Bad(b *Box) {
	var x mut Setter = &W{b}
	x.Set()
}
`}}, "its value-receiver methods expect its mut fields"},
		{"Open Case 1a: same-realm plain 0.10 read-only interface assertion on Box{P mut *T} value receiver blocked at assertion", []icbPkg{
			{vicP, "0.10", `
type T struct{ N int }
var saved = &T{N: 1}
type box struct{ P mut *T }
func (b box) Set() { b.P.N = 99 }
type Setter interface{ Set() }
func Do(cur realm) int {
	var x any = box{P: saved}
	x.(Setter).Set()
	return saved.N
}
`}}, "requires a mut receiver, but interface method is read-only"},
		{"Open Case 1a-09: same-realm plain 0.9 interface call on Box{P mut *T} value receiver blocked at runtime by Rule (a)", []icbPkg{
			{"gno.land/p/demo/oc1i09", "0.9", `type Setter interface{ Set() }`},
			{vicP, "0.10", `
import "gno.land/p/demo/oc1i09"
type T struct{ N int }
var saved = &T{N: 1}
type box struct{ P mut *T }
func (b box) Set() { b.P.N = 99 }
func Do(cur realm) int {
	var x any = box{P: saved}
	x.(oc1i09.Setter).Set()
	return saved.N
}
`}}, "cannot modify read-only object"},
		{"Open Case 1b: cross-realm plain interface call on Box{P mut *T} value receiver blocked at runtime", []icbPkg{
			{vicP, "0.10", `
type T struct{ N int }
var saved = &T{N: 1}
type box struct{ P mut *T }
func (b box) Set() { b.P.N = 99 }
var X any = box{P: saved}
`},
			{evilP, "0.10", `
import "` + vicP + `"
type Setter interface{ Set() }
func Do(cur realm) int {
	vic.X.(Setter).Set()
	return 0
}
`}}, "read-only"},
		{"Open Case 2a: direct crossing method call on ro pointer *Inner allowed by design (R1.5)", []icbPkg{
			{vicP, "0.10", `
type Inner struct{ N int }
var saved = &Inner{N: 1}
func Get() *Inner { return saved }
func (p mut *Inner) Set(cur realm) { p.N++ }
`},
			{evilP, "0.10", `
import "` + vicP + `"
func Do(cur realm) int {
	ro := vic.Get()
	ro.Set(cross(cur))
	return ro.N
}
`}}, "ok: (2 int)"},
		{"Open Case 2b: crossing method via non-mut embedded *Inner into mut Setter refused at deploy", []icbPkg{
			{vicP, "0.10", `
type Inner struct{ N int }
var saved = &Inner{N: 1}
func Get() *Inner { return saved }
func (p mut *Inner) Set(cur realm) { p.N++ }
`},
			{evilP, "0.10", `
import "` + vicP + `"
type Setter interface{ Set(cur realm) }
type W struct{ *vic.Inner }
func Do(cur realm) int {
	ro := vic.Get()
	var x mut Setter = &W{ro}
	x.Set(cross(cur))
	return ro.N
}
`}}, "promoted mut receiver traverses a non-mut embedded pointer"},

		// --- Polish Item 1: pure 0.10/unnamed func adapters into mut I / mut any ---
		{"P1a: plain 0.10 func adapter (writerFunc) satisfies mut Writer directly and via mut any", []icbPkg{
			{evilP, "0.10", `
type Writer interface { Write(p []byte) int }
type writerFunc func(p []byte) int
func (f writerFunc) Write(p []byte) int { return f(p) }
func use(w mut Writer) int { return w.Write([]byte("hello")) }
func Do(cur realm) int {
	wf := writerFunc(func(p []byte) int { return len(p) })
	n1 := use(wf)
	var a mut any = wf
	n2 := a.(mut Writer).Write([]byte("hi"))
	n3 := 0
	switch v := a.(type) {
	case mut Writer:
		n3 = v.Write([]byte("abc"))
	}
	return n1*100 + n2*10 + n3
}
`}}, "ok: (523 int)"},
		{"P1b: plain func boxed in mut any cannot widen to mut func via assert or switch", []icbPkg{
			{evilP, "0.10", `
func Do(cur realm) int {
	var f func() int = func() int { return 1 }
	var a mut any = f
	if _, ok := a.(mut func() int); ok {
		return 1
	}
	switch a.(type) {
	case mut func() int:
		return 2
	}
	return a.(func() int)()
}
`}}, "ok: (1 int)"},
		{"P1b2: plain func boxed in mut any panics on 1-result mut func assert", []icbPkg{
			{evilP, "0.10", `
func Do(cur realm) int {
	var f func() int = func() int { return 1 }
	var a mut any = f
	g := a.(mut func() int)
	return g()
}
`}}, "is not of type mut func() int"},
		{"P1c: nested []func() boxed in mut any cannot widen to mut []mut func()", []icbPkg{
			{evilP, "0.10", `
func Do(cur realm) int {
	s := []func() int{func() int { return 1 }}
	var a mut any = s
	if _, ok := a.(mut []mut func() int); ok {
		return 1
	}
	return 0
}
`}}, "ok: (0 int)"},
		{"P1d: genuine mut func and named mut MyF survive mut any round-trip", []icbPkg{
			{evilP, "0.10", `
type CounterFn func() int
func makeCounter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
func makeNamed() mut CounterFn {
	c := 10
	return func() int { c++; return c }
}
var box1 mut any = makeCounter()
var box2 mut any = makeNamed()
func Do(cur realm) int {
	f1 := box1.(mut func() int)
	f2 := box2.(mut CounterFn)
	return f1()*100 + f2()
}
`}}, "ok: (111 int)"},
		{"P1e1: RO-projected mut func field cannot enter mut any", []icbPkg{
			{evilP, "0.10", `
type H struct{ f mut func() int }
func peek(h *H) mut any {
	return h.f
}
func Do(cur realm) int { return 0 }
`}}, "cannot pass or assign read-only value"},
		{"P1e2: RO-projected named mut MyF field cannot enter mut any", []icbPkg{
			{evilP, "0.10", `
type MyF func() int
type H struct{ f mut MyF }
func peek(h *H) mut any {
	return h.f
}
func Do(cur realm) int { return 0 }
`}}, "cannot pass or assign read-only value"},
		{"P1f1: plain func type with mut-receiver method refused directly for mut Runner", []icbPkg{
			{libP, "0.10", `
type Runner interface { Run() int }
type W func() int
func (w mut W) Run() int { return w() }
`},
			{evilP, "0.10", `
import "` + libP + `"
func Do(cur realm) int {
	var w iob.W = func() int { return 7 }
	var r mut iob.Runner = w
	return r.Run()
}
`}}, "requires a mut receiver"},
		{"P1f2: plain func type with mut-receiver method refused via mut any -> mut Runner", []icbPkg{
			{libP, "0.10", `
type Runner interface { Run() int }
type W func() int
func (w mut W) Run() int { return w() }
`},
			{evilP, "0.10", `
import "` + libP + `"
func Do(cur realm) int {
	var w iob.W = func() int { return 7 }
	var a mut any = w
	if _, ok := a.(mut iob.Runner); ok {
		return 1
	}
	switch a.(type) {
	case mut iob.Runner:
		return 2
	}
	return 0
}
`}}, "ok: (0 int)"},
		{"P1f3: mut W func type with mut-receiver method succeeds via mut any -> mut Runner", []icbPkg{
			{libP, "0.10", `
type Runner interface { mut Run() int }
type W func() int
func (w mut W) Run() int { return w() }
func MakeW() mut W {
	c := 4
	return func() int { c++; return c }
}
`},
			{evilP, "0.10", `
import "` + libP + `"
var box mut any = iob.MakeW()
func Do(cur realm) int {
	return box.(mut iob.Runner).Run()
}
`}}, "ok: (5 int)"},
		{"P1g1: 0.9 named func type refused directly for mut Runner", []icbPkg{
			{libP, "0.9", `
type F func() int
func (f F) Run() int { return f() }
`},
			{evilP, "0.10", `
import "` + libP + `"
type Runner interface { Run() int }
func Do(cur realm) int {
	var f iob.F = func() int { return 1 }
	var r mut Runner = f
	return r.Run()
}
`}}, "cannot pass or assign read-only value"},
		{"P1g2: 0.9 named func type refused for mut any (blocks two-step route)", []icbPkg{
			{libP, "0.9", `
type F func() int
func (f F) Run() int { return f() }
`},
			{evilP, "0.10", `
import "` + libP + `"
func Do(cur realm) int {
	var f iob.F = func() int { return 1 }
	var a mut any = f
	_ = a
	return 0
}
`}}, "cannot pass or assign read-only value"},
		{"P1h: func(mut *T) boxed in mut any cannot assert to func(*T)", []icbPkg{
			{libP, "0.10", `
type T struct{ N int }
func Inc(p mut *T) { p.N++ }
`},
			{evilP, "0.10", `
import "` + libP + `"
func Do(cur realm) int {
	var f func(mut *iob.T) = iob.Inc
	var a mut any = f
	if _, ok := a.(func(*iob.T)); ok {
		return 1
	}
	return 0
}
`}}, "ok: (0 int)"},
		{"P1i: mut func boxed in mut any cannot drop mut to plain func", []icbPkg{
			{evilP, "0.10", `
func makeCounter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
var box mut any = makeCounter()
func Do(cur realm) int {
	if _, ok := box.(func() int); ok {
		return 1
	}
	return 0
}
`}}, "ok: (0 int)"},
		{"P1j: unnamed struct{ f func() } allowed in mut any; RO-projected struct{ f mut func() } refused; cannot widen to struct{ f mut func() }", []icbPkg{
			{evilP, "0.10", `
func Do(cur realm) int {
	s := struct{ f func() int }{f: func() int { return 9 }}
	var a mut any = s
	if _, ok := a.(struct{ f mut func() int }); ok {
		return 1
	}
	return a.(struct{ f func() int }).f()
}
`}}, "ok: (9 int)"},
		{"P1j2: RO-projected unnamed struct{ f mut func() } refused for mut any", []icbPkg{
			{evilP, "0.10", `
func peek(p *struct{ f mut func() int }) mut any {
	return *p
}
func Do(cur realm) int { return 0 }
`}}, "cannot pass or assign read-only value"},
		{"P1j3: RO-projected unnamed struct{ f mut MyF } refused for mut any", []icbPkg{
			{evilP, "0.10", `
type MyF func() int
func peek(p *struct{ f mut MyF }) mut any {
	return *p
}
func Do(cur realm) int { return 0 }
`}}, "cannot pass or assign read-only value"},
		{"P1j4: RO-projected [1]mut MyF refused for mut any", []icbPkg{
			{evilP, "0.10", `
type MyF func() int
func peek(p *[1]mut MyF) mut any {
	return *p
}
func Do(cur realm) int { return 0 }
`}}, "cannot pass or assign read-only value"},
		{"P1j5: assigning struct{ f mut func() } to struct{ f func() } refused at deploy", []icbPkg{
			{evilP, "0.10", `
func makeCounter() mut func() int {
	c := 0
	return func() int { c++; return c }
}
func Do(cur realm) int {
	s := struct{ f mut func() int }{f: makeCounter()}
	var ro struct{ f func() int } = s
	return ro.f()
}
`}}, "incompatible mut/scoped qualifiers"},
		{"P1k1: double RO-projected mut MyF (p.in.f) still refused for mut any", []icbPkg{
			{evilP, "0.10", `
type MyF func() int
func leak(p *struct{ in *struct{ f mut MyF } }) int {
	var a mut any = p.in.f
	return a.(mut MyF)()
}
func Do(cur realm) int { return 0 }
`}}, "cannot pass or assign read-only value"},
		{"P1k2: method returning mut func() refused for plain interface returning func()", []icbPkg{
			{libP, "0.10", `
type S struct{ f mut func() int }
func NewS() mut *S {
	c := 0
	return &S{f: func() int { c++; return c }}
}
func (s mut *S) Get() mut func() int { return s.f }
`},
			{evilP, "0.10", `
import "` + libP + `"
type Getter interface{ mut Get() func() int }
func Do(cur realm) int {
	var g mut Getter = iob.NewS()
	var a mut any = g.Get()
	return a.(mut func() int)()
}
`}}, "has incompatible mut/scoped result qualifier"},
		{"P1k3: method returning struct{ F mut func() } refused for plain interface returning struct{ F func() }", []icbPkg{
			{libP, "0.10", `
type S struct{ f mut func() int }
func NewS() mut *S {
	c := 0
	return &S{f: func() int { c++; return c }}
}
func (s mut *S) Get() struct{ F mut func() int } { return struct{ F mut func() int }{F: s.f} }
`},
			{evilP, "0.10", `
import "` + libP + `"
type Getter interface{ mut Get() struct{ F func() int } }
func Do(cur realm) int {
	var g mut Getter = iob.NewS()
	var a mut any = g.Get()
	_ = a
	return 0
}
`}}, "has incompatible mut/scoped result qualifier"},
		{"P1k4: method returning []mut func() refused for plain interface returning []func()", []icbPkg{
			{libP, "0.10", `
type S struct{ f mut func() int }
func NewS() mut *S {
	c := 0
	return &S{f: func() int { c++; return c }}
}
func (s mut *S) Get() []mut func() int { return []mut func() int{s.f} }
`},
			{evilP, "0.10", `
import "` + libP + `"
type Getter interface{ mut Get() []func() int }
func Do(cur realm) int {
	var g mut Getter = iob.NewS()
	var a mut any = g.Get()[0]
	_ = a
	return 0
}
`}}, "has incompatible mut/scoped result qualifier"},
		{"P1k5: method returning *struct{ F mut func() } refused for plain interface returning *struct{ F func() }", []icbPkg{
			{libP, "0.10", `
type S struct{ f mut func() int }
func NewS() mut *S {
	c := 0
	return &S{f: func() int { c++; return c }}
}
func (s mut *S) Get() *struct{ F mut func() int } { return &struct{ F mut func() int }{F: s.f} }
`},
			{evilP, "0.10", `
import "` + libP + `"
type Getter interface{ mut Get() *struct{ F func() int } }
func Do(cur realm) int {
	var g mut Getter = iob.NewS()
	var a mut any = g.Get().F
	_ = a
	return 0
}
`}}, "has incompatible mut/scoped result qualifier"},
		{"P1k6: method returning map[string]mut func() refused for plain interface returning map[string]func()", []icbPkg{
			{libP, "0.10", `
type S struct{ f mut func() int }
func NewS() mut *S {
	c := 0
	return &S{f: func() int { c++; return c }}
}
func (s mut *S) Get() map[string]mut func() int { return map[string]mut func() int{"k": s.f} }
`},
			{evilP, "0.10", `
import "` + libP + `"
type Getter interface{ mut Get() map[string]func() int }
func Do(cur realm) int {
	var g mut Getter = iob.NewS()
	var a mut any = g.Get()["k"]
	_ = a
	return 0
}
`}}, "has incompatible mut/scoped result qualifier"},
		{"P1k7: method returning func() mut func() refused for plain interface returning func() func()", []icbPkg{
			{libP, "0.10", `
type S struct{}
func (s *S) Get() func() mut func() int {
	return func() mut func() int {
		c := 0
		return func() int { c++; return c }
	}
}
`},
			{evilP, "0.10", `
import "` + libP + `"
type Getter interface{ Get() func() func() int }
func Do(cur realm) int {
	var g Getter = &iob.S{}
	var a mut any = g.Get()()
	_ = a
	return 0
}
`}}, "has incompatible mut/scoped result qualifier"},
		{"P1k8a: method taking func(mut func()) refused for plain interface taking func(func())", []icbPkg{
			{libP, "0.10", `
type S struct{}
func (s *S) Take(cb func(mut func() int)) {}
`},
			{evilP, "0.10", `
import "` + libP + `"
type Taker interface{ Take(cb func(func() int)) }
func Do(cur realm) int {
	var t Taker = &iob.S{}
	_ = t
	return 0
}
`}}, "takes a mut/scoped parameter or returns a scoped value"},
		{"P1k8b: method taking func(mut func()) refused for mut interface taking func(func())", []icbPkg{
			{libP, "0.10", `
type S struct{}
func (s *S) Take(cb func(mut func() int)) {}
`},
			{evilP, "0.10", `
import "` + libP + `"
type Taker interface{ Take(cb func(func() int)) }
func Do(cur realm) int {
	var t mut Taker = &iob.S{}
	_ = t
	return 0
}
`}}, "has incompatible mut/scoped parameter qualifier"},
		{"P1k9: method returning mut interface{ M() mut func() } refused for plain interface returning interface{ M() func() }", []icbPkg{
			{libP, "0.10", `
type S struct{}
func (s *S) Get() mut interface{ M() mut func() int } { return nil }
`},
			{evilP, "0.10", `
import "` + libP + `"
type Getter interface{ Get() interface{ M() func() int } }
func Do(cur realm) int {
	var g Getter = &iob.S{}
	_ = g
	return 0
}
`}}, "has incompatible mut/scoped result qualifier"},
		{"P1k10: cross-package interface narrowing M(mut *T) -> M(*T) refused at deploy", []icbPkg{
			{libP, "0.10", `
type T struct{ N int }
type MutI interface{ M(p mut *T) }
`},
			{evilP, "0.10", `
import "` + libP + `"
type PlainI interface{ M(p *iob.T) }
func bad(x iob.MutI) PlainI { return x }
func Do(cur realm) int { return 0 }
`}}, "incompatible mut/scoped qualifiers"},
		{"P1k11a: embedded interface on actual side A{Inner{M() mut func()}} -> B{M() func()} refused", []icbPkg{
			{libP, "0.10", `
type Inner interface{ M() mut func() int }
type A interface{ Inner }
`},
			{evilP, "0.10", `
import "` + libP + `"
type B interface{ M() func() int }
func bad(a mut iob.A) B { return a }
func Do(cur realm) int { return 0 }
`}}, "incompatible mut/scoped qualifiers"},
		{"P1k11b: embedded interface on expected side A{M() mut func()} -> B{Inner{M() func()}} refused", []icbPkg{
			{libP, "0.10", `
type A interface{ M() mut func() int }
`},
			{evilP, "0.10", `
import "` + libP + `"
type Inner interface{ M() func() int }
type B interface{ Inner }
func bad(a mut iob.A) B { return a }
func Do(cur realm) int { return 0 }
`}}, "incompatible mut/scoped qualifiers"},
		{"P1k12: positive cross-package interface assignments M(*T)->M(*T) and M(mut *T)->M(mut *T) accepted", []icbPkg{
			{libP, "0.10", `
type T struct{ N int }
type ReadA interface{ R(p *T) int }
type WriteA interface{ W(p mut *T) int }
type impl struct{}
func (*impl) R(p *T) int     { return p.N }
func (*impl) W(p mut *T) int { p.N++; return p.N }
func NewR() ReadA      { return &impl{} }
func NewW() mut WriteA { return &impl{} }
`},
			{evilP, "0.10", `
import "` + libP + `"
type ReadB interface{ R(p *iob.T) int }
type WriteB interface{ W(p mut *iob.T) int }
func Do(cur realm) int {
	t := &iob.T{N: 10}
	var rb ReadB = iob.NewR()
	var wb mut WriteB = iob.NewW()
	return rb.R(t)*100 + wb.W(t)
}
`}}, "ok: (1011 int)"},
		{"P1k13: same-package unexported interface method narrowing m() mut func() -> m() func() refused", []icbPkg{
			{evilP, "0.10", `
type mutI interface{ m() mut func() int }
type plainI interface{ m() func() int }
func bad(a mut mutI) plainI { return a }
func Do(cur realm) int { return 0 }
`}}, "incompatible mut/scoped qualifiers"},

		// --- Polish Item 2: unbound crossing method (isUnboundCrossing) ---
		{"P2a: plain cross-realm interface Setter satisfied by ro *vic.Inner and called with cross", []icbPkg{
			{vicP, "0.10", `
type Inner struct{ N int }
var saved = &Inner{N: 1}
func Get() *Inner { return saved }
func (p mut *Inner) Set(cur realm) { p.N++ }
`},
			{evilP, "0.10", `
import "` + vicP + `"
type Setter interface{ Set(cur realm) }
func Do(cur realm) int {
	ro := vic.Get()
	var x Setter = ro
	x.Set(cross(cur))
	return ro.N
}
`}}, "ok: (2 int)"},
		{"P2b: plain cross-realm interface Setter satisfied by embedded &W{ro} and called with cross", []icbPkg{
			{vicP, "0.10", `
type Inner struct{ N int }
var saved = &Inner{N: 1}
func Get() *Inner { return saved }
func (p mut *Inner) Set(cur realm) { p.N++ }
`},
			{evilP, "0.10", `
import "` + vicP + `"
type Setter interface{ Set(cur realm) }
type W struct{ *vic.Inner }
func Do(cur realm) int {
	ro := vic.Get()
	var x Setter = &W{ro}
	x.Set(cross(cur))
	return ro.N
}
`}}, "ok: (2 int)"},
		{"P2c: same-realm non-crossing call through plain Setter on ro *Inner blocked at runtime", []icbPkg{
			{evilP, "0.10", `
type Inner struct{ N int }
var saved = &Inner{N: 1}
func (p mut *Inner) Set(cur realm) { p.N++ }
type Setter interface{ Set(cur realm) }
func Do(cur realm) int {
	var ro *Inner = saved
	var x Setter = ro
	x.Set(cur)
	return saved.N
}
`}}, "cannot modify read-only object"},
		{"P2d1: same-realm non-crossing call through mut Setter on &W{ro} refused at deploy", []icbPkg{
			{evilP, "0.10", `
type Inner struct{ N int }
var saved = &Inner{N: 1}
func (p mut *Inner) Set(cur realm) { p.N++ }
type Setter interface{ Set(cur realm) }
type W struct{ *Inner }
func Do(cur realm) int {
	var ro *Inner = saved
	var x mut Setter = &W{ro}
	x.Set(cur)
	return saved.N
}
`}}, "promoted mut receiver traverses a non-mut embedded pointer"},
		{"P2d2: same-realm non-crossing call through mut Setter on &W2{mutInner} succeeds", []icbPkg{
			{evilP, "0.10", `
type Inner struct{ N int }
var saved = &Inner{N: 1}
func (p mut *Inner) Set(cur realm) { p.N++ }
type Setter interface{ Set(cur realm) }
type W2 struct{ mut *Inner }
func Do(cur realm) int {
	var x mut Setter = &W2{saved}
	x.Set(cur)
	return saved.N
}
`}}, "ok: (2 int)"},
		{"P2e: embedded crossing interface works with cross", []icbPkg{
			{vicP, "0.10", `
type Inner struct{ N int }
var saved = &Inner{N: 1}
func Get() *Inner { return saved }
func (p mut *Inner) Set(cur realm) { p.N++ }
`},
			{evilP, "0.10", `
import "` + vicP + `"
type Setter interface{ Set(cur realm) }
type W struct{ Setter }
func Do(cur realm) int {
	ro := vic.Get()
	var x Setter = W{ro}
	x.Set(cross(cur))
	return ro.N
}
`}}, "ok: (2 int)"},
		{"P2f1: method returning mut []byte satisfies mut ByteViewer covariantly", []icbPkg{
			{libP, "0.10", `
type Buf struct{ data mut []byte }
func NewBuf() mut *Buf { return &Buf{data: []byte{1, 2, 3}} }
func (b mut *Buf) Bytes() mut []byte { return b.data }
`},
			{evilP, "0.10", `
import "` + libP + `"
type ByteViewer interface{ mut Bytes() []byte }
func Do(cur realm) int {
	b := iob.NewBuf()
	var v mut ByteViewer = b
	return len(v.Bytes())
}
`}}, "ok: (3 int)"},
		{"P2f2: plain interface method declaring mut result refused at deploy", []icbPkg{
			{evilP, "0.10", `
type T struct{ N int }
type Getter interface{ get(cur realm) mut *T }
func Do(cur realm) int { return 0 }
`}}, "cannot return mut type"},
		{"P2g: crossing method on value receiver holding mut field (even unexported or via struct{*S}) refused by Law B1", []icbPkg{
			{evilP, "0.10", `
type T struct{ N int }
type s struct{ P mut *T }
func (b s) set(cur realm) { b.P.N++ }
type W struct{ *s }
func Do(cur realm) int { return 0 }
`}}, "crossing method set can have a mut receiver only when its type is a struct or array of this realm"},

		// --- Polish Item 3: 0.9 non-struct value type into mut I + 0.9 direct non-mut pointer diagnostic ---
		{"P3a: 0.9 named primitive value type satisfies mut Stringer directly and via mut any", []icbPkg{
			{libP, "0.9", `
type Name string
func (n Name) String() string { return string(n) }
`},
			{evilP, "0.10", `
import "` + libP + `"
type Stringer interface { String() string }
func Do(cur realm) string {
	var s mut Stringer = iob.Name("hi")
	var a mut any = iob.Name("ok")
	return s.String() + ":" + a.(mut Stringer).String()
}
`}}, `ok: ("hi:ok" string)`},
		{"P3b: direct non-mut 0.9 pointer refused for mut Setter without embedded-pointer diagnostic", []icbPkg{
			{libP, "0.9", `
type T struct{ N int }
func (t *T) Set() { t.N++ }
`},
			{evilP, "0.10", `
import "` + libP + `"
type Setter interface { Set() }
func Do(cur realm) int {
	var p *iob.T = &iob.T{}
	var s mut Setter = p
	s.Set()
	return p.N
}
`}}, "cannot pass or assign read-only value"},
		{"P3c: 0.9 named primitive with pointer-receiver method refused when held as non-mut pointer", []icbPkg{
			{libP, "0.9", `
type Name string
func (n *Name) Set() { *n = "x" }
`},
			{evilP, "0.10", `
import "` + libP + `"
type Setter interface { Set() }
func Do(cur realm) string {
	n := iob.Name("a")
	var p *iob.Name = &n
	var s mut Setter = p
	s.Set()
	return string(*p)
}
`}}, "cannot pass or assign read-only value"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := icbRunWarmAndCold(t, tc.pkgs...); !strings.Contains(got, tc.want) {
				t.Errorf("got %q, want it to contain %q", got, tc.want)
			}
		})
	}
}
