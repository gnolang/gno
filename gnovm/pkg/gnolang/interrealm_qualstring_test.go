package gnolang

import (
	"strings"
	"testing"
)

// A pooled writer used by qualTypeString must not print qualifiers afterwards.
func TestQualTypeStringDoesNotLeak(t *testing.T) {
	pt := &PointerType{Elt: IntType, Mut: true}
	if got := qualTypeString(pt); got != "mut *int" {
		t.Fatalf("qualTypeString = %q", got)
	}
	if got := qualTypeString(&InterfaceType{}); got != "any" {
		t.Fatalf("qualTypeString(any) = %q", got)
	}
	if got := qualTypeString(&InterfaceType{Mut: true}); got != "mut any" {
		t.Fatalf("qualTypeString(mut any) = %q", got)
	}
	if got := qualTypeString(gRealmType); got != "realm" {
		t.Fatalf("qualTypeString(realm) = %q", got)
	}
	if got := qualTypeString(nil); got != "<nil>" {
		t.Fatalf("qualTypeString(nil) = %q", got)
	}
	for range 8 {
		if got := pt.String(); got != "*int" {
			t.Fatalf("String after qualTypeString = %q", got)
		}
		if got := (&InterfaceType{}).String(); got != "interface {}" {
			t.Fatalf("InterfaceType.String after qualTypeString = %q", got)
		}
	}
}

// TestInterrealmV3DiagnosticsClarity verifies distinct runtime mut-assert
// reasons (read-only mode, immutable package, foreign realm) and the
// value-receiver mut-fields hint.
func TestInterrealmV3DiagnosticsClarity(t *testing.T) {
	lib := icbPkg{"gno.land/p/demo/diaglib", "0.10", `
type Box struct{ V int }
var Global = &Box{V: 1}
func Put(a mut any) *Box { return a.(mut *Box) }
`}
	own := icbPkg{"gno.land/r/demo/diagown", "0.10", `
import "gno.land/p/demo/diaglib"
var g = &diaglib.Box{V: 1}
func Get() *diaglib.Box { return g }
`}
	put09 := icbPkg{"gno.land/p/demo/diagput9", "0.9", `
import "gno.land/p/demo/diaglib"
func BounceLib(x any) int { return diaglib.Put(x).V }
`}
	cases := []struct {
		name string
		pkgs []icbPkg
		want string
	}{
		{
			"mut_assert_immutable_pkg",
			[]icbPkg{lib, own, put09, {"gno.land/r/demo/diag1", "0.10", `
import ("gno.land/p/demo/diaglib"; "gno.land/p/demo/diagput9")
func Do(cur realm) int { return diagput9.BounceLib(diaglib.Global) }
`}},
			"gno 0.10: cannot assert mut *gno.land/p/demo/diaglib.Box: object belongs to an immutable package",
		},
		{
			"mut_assert_foreign_realm",
			[]icbPkg{lib, own, put09, {"gno.land/r/demo/diag2", "0.10", `
import ("gno.land/r/demo/diagown"; "gno.land/p/demo/diagput9")
func Do(cur realm) int { return diagput9.BounceLib(diagown.Get()) }
`}},
			"gno 0.10: cannot assert mut *gno.land/p/demo/diaglib.Box: object is owned by another realm",
		},
		{
			"mut_assert_readonly_mode",
			[]icbPkg{lib, own, put09, {"gno.land/r/demo/diag3", "0.10", `
import ("gno.land/p/demo/diaglib"; "gno.land/p/demo/diagput9")
var saved = &diaglib.Box{V: 7}
func Peek() int { return diagput9.BounceLib(saved) }
func Do(cur realm) int { return Peek() }
`}},
			"gno 0.10: cannot assert mut *gno.land/p/demo/diaglib.Box in read-only mode",
		},
		{
			"valrecv_mut_fields_hint",
			[]icbPkg{{"gno.land/p/demo/diagvr", "0.10", `
type S struct{ P mut *int }
func (s S) Show() {}
func Peek(x *S) { x.Show() }
`}},
			"gno 0.10: cannot use value-receiver method Show on read-only gno.land/p/demo/diagvr.S: type gno.land/p/demo/diagvr.S has mut fields (use a pointer receiver or a mut value)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := icbRun(tc.pkgs...)
			if !strings.Contains(got, tc.want) {
				t.Fatalf("got %q, want it to contain %q", got, tc.want)
			}
		})
	}
}
