package parser

import (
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
