package gnolang

import (
	"strings"
	"testing"
)

// A value receiver whose struct holds a mut field carries write access, so
// its method runs like one with a mut receiver: writable when its own realm
// calls it, read-only when another realm reaches it.
func TestInterrealmV3ValueRecvMutField(t *testing.T) {
	const (
		rP = "gno.land/r/demo/vrm"
		eP = "gno.land/r/demo/vre"
	)
	own := func(body string) icbPkg {
		return icbPkg{rP, "0.10", `type T struct{ F int }
type box struct{ P mut *T }
type PBox struct{ P mut *T }
type W interface{ Bump() }
var g = &T{}
func (b box) Bump() { b.P.F++ }
func (b mut *PBox) bump() { b.P.F++ }
func F() int { return g.F }
` + body}
	}
	cases := []struct {
		name string
		pkgs []icbPkg
		want string
	}{
		{"value receiver, own call", []icbPkg{own("func Do(cur realm) int { b := box{P: g}; b.Bump(); return g.F }\n")}, "ok: (1 int)"},
		{"mut pointer receiver, own call", []icbPkg{own("func Do(cur realm) int { b := &PBox{P: g}; b.bump(); return g.F }\n")}, "ok: (1 int)"},
		{"value receiver with mut field cannot satisfy plain interface", []icbPkg{own("func Get(cur realm) W { return box{P: g} }\n")}, "requires a mut receiver"},
		{"exported value receiver with mut field refused by Law B1", []icbPkg{{rP, "0.10", `type T struct{ F int }
type Box struct{ P mut *T }
func (b Box) Bump() { b.P.F++ }
`}}, "Law B1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := icbRun(tc.pkgs...); !strings.Contains(got, tc.want) {
				t.Errorf("got %q, want it to contain %q", got, tc.want)
			}
		})
	}
}
