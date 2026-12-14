package gnolang

import (
	"strings"
	"testing"
)

type gapCase struct {
	name string
	pkgs []icbPkg
	want string
}

func runGapCases(t *testing.T, cases []gapCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := icbRun(tc.pkgs...); !strings.Contains(got, tc.want) {
				t.Errorf("got %q, want it to contain %q", got, tc.want)
			}
		})
	}
}

// A package variable has its declared type; only one declared without a
// type from a fresh value or a call returning mut is inferred mut.
func TestInterrealmV3GlobalDeclaredType(t *testing.T) {
	const vicP = "gno.land/r/demo/vic"
	const roWrite = "cannot mutate read-only reference"
	const roPass = "cannot pass or assign read-only value"
	lib := icbPkg{"gno.land/p/demo/lib", "0.10", "type T struct{ F int }\nfunc New() mut *T { return &T{} }\n"}
	imp := "import \"gno.land/p/demo/lib\"\n"
	vic := func(body string) icbPkg {
		head := ""
		if strings.HasPrefix(body, "import") {
			i := strings.IndexByte(body, '\n') + 1
			head, body = body[:i], body[i:]
		}
		return icbPkg{vicP, "0.10", head + "type Item struct{ F int }\n" + body}
	}
	cases := []gapCase{
		{"typed pointer stays read-only", []icbPkg{vic("var saved *Item\nfunc Keep(cur realm, p *Item) { saved = p }\nfunc Bump(cur realm) { saved.F = 666 }\n")}, roWrite},
		{"typed any is not mut any", []icbPkg{vic("var saved any\nfunc Keep(cur realm, p any) { saved = p }\nfunc Bump(cur realm) { saved.(mut *Item).F = 7 }\n")}, "cannot perform mutable type assertion"},
		{"typed slice stays read-only", []icbPkg{vic("var s []int\nfunc Bump(cur realm) { s[0] = 1 }\n")}, roWrite},
		{"typed map stays read-only", []icbPkg{vic("var m map[string]int\nfunc Bump(cur realm) { m[\"a\"] = 1 }\n")}, roWrite},
		{"typed pointer set by init stays read-only", []icbPkg{vic("var g *Item\nfunc init() { g = &Item{} }\nfunc Bump(cur realm) { g.F = 1 }\n")}, roWrite},
		{"typed pointer may hold a read-only value", []icbPkg{vic("var saved *Item\nfunc Keep(cur realm, p *Item) { saved = p }\nfunc Do(cur realm) int { Keep(cur, &Item{F: 4}); return saved.F }\n")}, "ok: (4 int)"},
		{"inferred mut refuses a read-only value", []icbPkg{vic("var g = &Item{}\nfunc Keep(cur realm, p *Item) { g = p }\n")}, roPass},
		{"inferred mut refuses a read-only value in a slice", []icbPkg{vic("var s = []int{1}\nfunc Keep(cur realm, p []int) { s = p }\n")}, roPass},
		{"inferred mut from fresh values and constructors", []icbPkg{lib, vic(imp + `var g = &Item{}
var s = []int{1}
var m = map[string]int{}
var mk = make(map[string]int)
var n = new(Item)
var c = lib.New()
var e mut *Item
func init() { e = &Item{} }
func Do(cur realm) int { g.F = 1; s[0] = 2; m["a"] = 3; mk["b"] = 4; n.F = 5; c.F = 6; e.F = 7; return g.F + s[0] + m["a"] + mk["b"] + n.F + c.F + e.F }
`)}, "ok: (28 int)"},
	}
	runGapCases(t, cases)
}

