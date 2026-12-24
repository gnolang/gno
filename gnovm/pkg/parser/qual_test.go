package parser

import (
	"bytes"
	"go/ast"
	"go/format"
	goparser "go/parser"
	"go/token"
	"testing"
)

func TestScanTypeQualifiers(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		wantQuals int
		wantTypes []TypeQual
	}{
		{
			name:      "plain_go_unchanged",
			src:       "package p\nfunc Foo(x *int, s []string, m map[string]int) any { return nil }\n",
			wantQuals: 0,
		},
		{
			name:      "mut_pointer_receiver_and_param",
			src:       "package p\nfunc (c mut *Counter) Inc(cur realm, s mut []int, m mut map[string]int) mut *Counter { return c }\n",
			wantQuals: 4,
			wantTypes: []TypeQual{TypeQualMut, TypeQualMut, TypeQualMut, TypeQualMut},
		},
		{
			name:      "mut_any_and_mut_interface",
			src:       "package p\nfunc F(w mut io.Writer, x mut any, y mut interface{ Write([]byte) (int, error) }) mut any { return x }\n",
			wantQuals: 4,
			wantTypes: []TypeQual{TypeQualMut, TypeQualMut, TypeQualMut, TypeQualMut},
		},
		{
			name:      "scoped_callback",
			src:       "package p\nfunc Iterate(t *Tree, cb scoped func(string, any) bool) {}\n",
			wantQuals: 1,
			wantTypes: []TypeQual{TypeQualScoped},
		},
		{
			name:      "type_assert_mut",
			src:       "package p\nfunc F(v mut any) { u, ok := v.(mut *User); _, _ = u, ok }\n",
			wantQuals: 2,
			wantTypes: []TypeQual{TypeQualMut, TypeQualMut},
		},
		{
			name:      "comments_and_strings_untouched",
			src:       "package p\n// mut *int scoped func()\nconst s = \"mut *int scoped func()\"\n",
			wantQuals: 0,
		},
		{
			name:      "mut_as_expression_identifier_untouched",
			src:       "package p\nfunc F() int { var mut int = 3; return mut * 2 }\n",
			wantQuals: 0,
		},
		{
			name:      "composite_lit_and_make",
			src:       "package p\nfunc F() { a := mut []int{1, 2}; b := make(mut map[string]int); _, _ = a, b }\n",
			wantQuals: 2,
			wantTypes: []TypeQual{TypeQualMut, TypeQualMut},
		},
		{
			name:      "multi_param_shared_type",
			src:       "package p\nfunc Swap(a, b mut *int) {}\n",
			wantQuals: 1,
			wantTypes: []TypeQual{TypeQualMut},
		},
		{
			name:      "variadic_mut_and_scoped",
			src:       "package p\nfunc F(xs ...mut *int) {}\nfunc G(cbs ...scoped func()) {}\n",
			wantQuals: 2,
			wantTypes: []TypeQual{TypeQualMut, TypeQualScoped},
		},
		{
			name:      "mut_variadic_slice",
			src:       "package p\nfunc F(xs mut ...string) {}\n",
			wantQuals: 1,
			wantTypes: []TypeQual{TypeQualMut},
		},
		{
			// `mut` before ...T is the qualifier: an unnamed parameter.
			name:      "mut_variadic_unnamed",
			src:       "package p\nfunc F(mut ...int) {}\n",
			wantQuals: 1,
			wantTypes: []TypeQual{TypeQualMut},
		},
		{
			name:      "mut_identifier_spread_untouched",
			src:       "package p\nfunc F(xs []int) []int { mut := xs; return append(mut, mut...) }\n",
			wantQuals: 0,
		},
		{
			name:      "mut_identifier_spread_trailing_comma",
			src:       "package p\nfunc F(xs ...int) {}\nfunc G(xs []int) { mut := xs; F(mut...,) }\n",
			wantQuals: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stripped, quals := ScanTypeQualifiers([]byte(tc.src))
			if len(stripped) != len(tc.src) {
				t.Fatalf("byte length drifted: got %d, want %d", len(stripped), len(tc.src))
			}
			if len(quals) != tc.wantQuals {
				t.Fatalf("got %d qualifiers (%v), want %d\nstripped:\n%s", len(quals), quals, tc.wantQuals, string(stripped))
			}
			// Verify stripped source parses cleanly with go/parser.
			fset := token.NewFileSet()
			if _, err := ParseFile(fset, "test.gno", stripped, ParseComments); err != nil {
				t.Fatalf("stripped source failed to parse: %v\nstripped:\n%s", err, string(stripped))
			}
			if tc.wantTypes != nil {
				counts := map[TypeQual]int{}
				for _, q := range quals {
					counts[q]++
				}
				wantCounts := map[TypeQual]int{}
				for _, q := range tc.wantTypes {
					wantCounts[q]++
				}
				for q, wc := range wantCounts {
					if counts[q] != wc {
						t.Errorf("qual %d: got count %d, want %d", q, counts[q], wc)
					}
				}
			}
		})
	}
}

func TestMaskUnmaskTypeQualifiersForFmt(t *testing.T) {
	src := []byte("package p\n\ntype T struct{}\n\nfunc (t mut *T) Set(cb scoped func(), xs mut ...string) (mut any, bool) {\n\t_ = (mut *T)(nil)\n\treturn nil, false\n}\n")
	masked, ok := MaskTypeQualifiersForFmt(src)
	if !ok {
		t.Fatal("expected qualifiers to be masked")
	}
	if string(masked) == string(src) {
		t.Fatal("expected masked source to differ from input")
	}
	restored := UnmaskTypeQualifiersFromFmt(masked)
	if string(restored) != string(src) {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", restored, src)
	}
}

// A variadic parameter may carry two marks: one on the slice, one on its elements.
func TestMaskUnmaskVariadicBothMut(t *testing.T) {
	for _, src := range []string{
		"package p\n\nfunc F(xs mut ...mut any) {}\n",
		"package p\n\nfunc F(xs mut ...mut *T) {}\n\nfunc G(ys mut ...mut []mut any) {}\n",
	} {
		masked, ok := MaskTypeQualifiersForFmt([]byte(src))
		if !ok {
			t.Fatalf("not masked: %s", src)
		}
		if got := string(UnmaskTypeQualifiersFromFmt(masked)); got != src {
			t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", got, src)
		}
	}
}

func fmtWithQualifiers(t *testing.T, src string) string {
	t.Helper()
	masked, _ := MaskTypeQualifiersForFmt([]byte(src))
	out, err := format.Source(masked)
	if err != nil {
		t.Fatalf("format: %v\nmasked:\n%s", err, masked)
	}
	return string(UnmaskTypeQualifiersFromFmt(out))
}

// Formatting keeps each qualifier on its type, in every list and position.
func TestFmtTypeQualifiersStayPut(t *testing.T) {
	src := `package p

type L struct {
	// doc
	mut *Base // trailing
	n int // n
	xs []mut *Base
	f func(mut *Base, ...mut *Base) mut *Base
}

type F func(mut *Base, mut *L) (mut *Base, mut []int)

func h(a mut *Base, cb scoped func(), xs mut ...int) (mut any, error) {
	var x mut any = a
	switch x.(type) {
	case nil, mut *Base:
	case mut *L, int:
	}
	_ = map[mut *Base]mut map[string]mut *Base{}
	s := "ᵍᵐ[x] /*__gno_qual_mut__*/x"
	// ᵍᵐ[x] /*__gno_qual_mut__*/ here
	_ = (mut *Base)(a)
	return s, nil
}
`
	want := `package p

type L struct {
	// doc
	mut *Base     // trailing
	n         int // n
	xs        []mut *Base
	f         func(mut *Base, ...mut *Base) mut *Base
}

type F func(mut *Base, mut *L) (mut *Base, mut []int)

func h(a mut *Base, cb scoped func(), xs mut ...int) (mut any, error) {
	var x mut any = a
	switch x.(type) {
	case nil, mut *Base:
	case mut *L, int:
	}
	_ = map[mut *Base]mut map[string]mut *Base{}
	s := "ᵍᵐ[x] /*__gno_qual_mut__*/x"
	// ᵍᵐ[x] /*__gno_qual_mut__*/ here
	_ = (mut *Base)(a)
	return s, nil
}
`
	got := fmtWithQualifiers(t, src)
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if again := fmtWithQualifiers(t, got); again != got {
		t.Fatalf("not stable:\n%s", again)
	}
}

// A qualifier on a call, assertion, index or key operand wraps only the
// operand's type, and a comment after a variadic `mut ...` stays put.
func TestFmtQualifiedOperands(t *testing.T) {
	src := `package p

func f(p mut *int, xs mut ... /* c */ mut *int) {
	_ = map[any]struct{}{mut any(p): {}}
	_ = map[any]int{mut any(p): 1}
	switch x := 1; v := mut any(p).(type) {
	case mut *int:
		_, _ = v, x
	}
	switch v := mut any(p).(type) {
	default:
		_ = v
	}
	defer scoped func() {
		_ = 1
	}()
	_ = scoped func() int { return 1 }() + 2
	_ = mut []int{1, 2}[0] + 3
	_ = mut any(p).(mut *int)
	_ = mut []byte("ab")[0:1]
}
`
	got := fmtWithQualifiers(t, src)
	if got != src {
		t.Fatalf("got:\n%s\nwant:\n%s", got, src)
	}
}

// Text that only looks like a wrap is left alone, in files without qualifiers too.
func TestUnmaskLeavesStringsAndComments(t *testing.T) {
	src := "package p\n\nvar s = \"ᵍᵐ[x] /*__gno_qual_mut__*/x\" // ᵍᵐ[y]\n"
	if got := string(UnmaskTypeQualifiersFromFmt([]byte(src))); got != src {
		t.Fatalf("got %q", got)
	}
}

// A file that does not parse keeps its positions, so the error points at it.
func TestMaskTypeQualifiersParseErrorKeepsOffsets(t *testing.T) {
	src := "package p\n\nfunc f(a mut *T) { x := }\n"
	masked, ok := MaskTypeQualifiersForFmt([]byte(src))
	if ok || len(masked) != len(src) {
		t.Fatalf("ok=%v masked=%q", ok, masked)
	}
}

func TestFmtInterfaceMethodMut(t *testing.T) {
	src := `package p

type Interface interface {
	Len() int // length
	Less(i, j int) bool // compare
	mut Swap(i, j int) // swap
	mut /* c */ Read(p mut []byte) (int, error)
}

var s = "ᵍᵐᵗ_Swap" // ᵍᵐᵗ_Write
`
	want := `package p

type Interface interface {
	Len() int           // length
	Less(i, j int) bool // compare
	mut Swap(i, j int)  // swap
	/* c */ mut Read(p mut []byte) (int, error)
}

var s = "ᵍᵐᵗ_Swap" // ᵍᵐᵗ_Write
`
	got := fmtWithQualifiers(t, src)
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if again := fmtWithQualifiers(t, got); again != got {
		t.Fatalf("not stable:\n%s", again)
	}
}

func TestWrapTypeQualifiersInterfaceMethodMut(t *testing.T) {
	src := `package p

type Writer interface {
	mut Write(p []byte) (int, error)
	Len() int
}
`
	stripped, quals := ScanTypeQualifiers([]byte(src))
	fset := token.NewFileSet()
	f, err := goparser.ParseFile(fset, "", stripped, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	base := fset.File(f.Pos()).Base()
	posQuals := make(map[token.Pos]TypeQual, len(quals))
	for off, q := range quals {
		posQuals[token.Pos(base+off)] = q
	}
	undo := WrapTypeQualifiers(f, posQuals)
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, f); err != nil {
		t.Fatalf("format.Node: %v", err)
	}
	undo()
	got := string(UnmaskTypeQualifiersFromFmt(buf.Bytes()))
	if got != src {
		t.Fatalf("got:\n%s\nwant:\n%s", got, src)
	}
	// Verify undo restored the AST method name.
	ts := f.Decls[0].(*ast.GenDecl).Specs[0].(*ast.TypeSpec)
	it := ts.Type.(*ast.InterfaceType)
	if name := it.Methods.List[0].Names[0].Name; name != "Write" {
		t.Fatalf("undo did not restore method name: got %q", name)
	}
}
